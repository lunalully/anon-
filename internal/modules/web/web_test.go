package web

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/lunalully/anon-/internal/collectors"
	"github.com/lunalully/anon-/internal/config"
	"github.com/lunalully/anon-/pkg/models"
)

type fakeSearcher struct {
	name    string
	results []collectors.SearchResult
	err     error
	fn      func(query string, limit int) ([]collectors.SearchResult, error)
	mu      sync.Mutex
	queries []string
	limits  []int
}

func (f *fakeSearcher) Name() string { return f.name }

func (f *fakeSearcher) Search(_ context.Context, query string, limit int) ([]collectors.SearchResult, error) {
	f.mu.Lock()
	f.queries = append(f.queries, query)
	f.limits = append(f.limits, limit)
	f.mu.Unlock()
	if f.fn != nil {
		return f.fn(query, limit)
	}
	if f.err != nil {
		return nil, f.err
	}
	if len(f.results) > limit {
		return f.results[:limit], nil
	}
	return f.results, nil
}

func TestWebCollectDedupesAndNormalizes(t *testing.T) {
	cfg := config.Default()
	cfg.Sources.Web.MaxResults = 2
	alpha := &fakeSearcher{name: "alpha", results: []collectors.SearchResult{
		{Provider: "alpha", Title: "Result One", URL: "https://one.example/a/", Snippet: " first   snippet "},
		{Provider: "alpha", Title: "", URL: "https://two.example/b", Snippet: "second"},
		{Provider: "alpha", Title: "Third", URL: "https://three.example/c"},
	}}
	beta := &fakeSearcher{name: "beta", results: []collectors.SearchResult{
		{Provider: "beta", Title: "Duplicate", URL: "https://one.example/a"},
		{Provider: "beta", Title: "Result Four", URL: "https://four.example/d", Snippet: "fourth", Metadata: map[string]string{"age": "2d"}},
	}}
	m := NewWithProviders(cfg, []collectors.Searcher{alpha, beta})
	res, err := m.Collect(context.Background(), models.Target{Type: models.TargetUsername, Value: "luna", Origin: models.OriginPrimary}, models.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(alpha.queries) != 1 || alpha.queries[0] != `"luna"` || alpha.limits[0] != 2 {
		t.Errorf("alpha call = queries %v limits %v", alpha.queries, alpha.limits)
	}
	if len(res.Evidence) != 3 {
		t.Fatalf("evidence = %d: %+v", len(res.Evidence), res.Evidence)
	}
	e0 := res.Evidence[0]
	if e0.Module != "web" || e0.Kind != "mention" || e0.Source != "alpha" || e0.URL != "https://one.example/a/" || e0.Confidence != models.ConfidenceLow {
		t.Errorf("evidence[0] = %+v", e0)
	}
	if e0.Snippet != "first snippet" || e0.Attributes.Query != "luna" || e0.Attributes.QueryOrigin != models.OriginPrimary || e0.Attributes.Domain != "one.example" || e0.Attributes.Verification != "search" {
		t.Errorf("evidence[0] attrs = %+v snippet=%q", e0.Attributes, e0.Snippet)
	}
	if res.Evidence[1].Value != "https://two.example/b" || res.Evidence[2].Value != "Result Four" || res.Evidence[2].Metadata["age"] != "2d" {
		t.Errorf("evidence ordering/content = %+v", res.Evidence)
	}
	src := map[string]models.SourceRun{}
	for _, s := range res.Sources {
		src[s.Source] = s
	}
	if src["alpha"].Status != "ok" || src["alpha"].Results != 2 || src["beta"].Results != 1 {
		t.Errorf("sources = %+v", res.Sources)
	}
	if src["beta"].Results != 1 || src["beta"].Status != "ok" {
		t.Errorf("duplicate URL not removed from beta count: %+v", src["beta"])
	}
}

func TestWebCollectHandlesErrorsAndEmptyResults(t *testing.T) {
	cfg := config.Default()
	cfg.Sources.Web.MaxResults = 5
	okS := &fakeSearcher{name: "ok", results: []collectors.SearchResult{{Title: "Hit", URL: "https://hit.example"}}}
	rate := &fakeSearcher{name: "rate", err: errors.New("rate API rate limit reached (HTTP 429)")}
	auth := &fakeSearcher{name: "auth", err: errors.New("auth API authentication/authorization failed (HTTP 401)")}
	empty := &fakeSearcher{name: "empty"}
	m := NewWithProviders(cfg, []collectors.Searcher{okS, rate, auth, empty})
	res, err := m.Collect(context.Background(), models.Target{Type: models.TargetPerson, Value: "Luna Example"}, models.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Evidence) != 1 {
		t.Errorf("evidence = %d", len(res.Evidence))
	}
	src := map[string]models.SourceRun{}
	for _, s := range res.Sources {
		src[s.Source] = s
	}
	if src["ok"].Status != "ok" || src["rate"].Status != "rate_limited" || src["auth"].Status != "error" || src["empty"].Status != "empty" {
		t.Errorf("source statuses = %+v", res.Sources)
	}
}

func TestWebLinkedInSiteSearchDiscovery(t *testing.T) {
	cfg := config.Default()
	cfg.Sources.Web.MaxResults = 10
	const liQuery = `site:linkedin.com/in "luna"`
	ddg := &fakeSearcher{name: "duckduckgo", results: []collectors.SearchResult{{Title: "DDG hit", URL: "https://ddg.example/hit"}}}
	brave := &fakeSearcher{name: "brave", fn: func(q string, limit int) ([]collectors.SearchResult, error) {
		switch q {
		case `"luna"`:
			return []collectors.SearchResult{{Title: "Luna site", URL: "https://luna.example", Snippet: "home"}}, nil
		case liQuery:
			return []collectors.SearchResult{
				{Title: "Luna Example - LinkedIn", URL: "https://www.linkedin.com/in/luna-example-123?trk=public_profile", Snippet: "LinkedIn snippet"},
				{Title: "Luna BR", URL: "https://br.linkedin.com/in/luna-br/", Snippet: "BR profile"},
				{Title: "Company page", URL: "https://www.linkedin.com/company/luna/"},
				{Title: "Lookalike host", URL: "https://evil.example/linkedin.com/in/luna"},
				{Title: "Empty slug", URL: "https://www.linkedin.com/in/"},
			}, nil
		}
		return nil, errors.New("unexpected query " + q)
	}}
	serper := &fakeSearcher{name: "serper", fn: func(q string, limit int) ([]collectors.SearchResult, error) {
		if q == liQuery {
			return []collectors.SearchResult{
				{Title: "Duplicate", URL: "https://www.linkedin.com/in/luna-example-123/"},
				{Title: "Second LinkedIn", URL: "https://www.linkedin.com/in/luna-second?originalSubdomain=br"},
			}, nil
		}
		return nil, nil
	}}
	m := NewWithProviders(cfg, []collectors.Searcher{ddg, brave, serper})
	res, err := m.Collect(context.Background(), models.Target{Type: models.TargetUsername, Value: "luna", Origin: models.OriginPrimary}, models.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(ddg.queries) != 1 || ddg.queries[0] != `"luna"` {
		t.Errorf("DuckDuckGo should only receive the primary query: %v", ddg.queries)
	}
	if len(brave.queries) != 2 || brave.queries[1] != liQuery {
		t.Errorf("Brave queries = %v, want primary + LinkedIn site query", brave.queries)
	}
	if len(serper.queries) != 2 || serper.queries[1] != liQuery {
		t.Errorf("Serper queries = %v, want primary + LinkedIn site query", serper.queries)
	}

	var liEvidence []models.Evidence
	for _, e := range res.Evidence {
		if e.Source == "linkedin" {
			liEvidence = append(liEvidence, e)
		}
	}
	if len(liEvidence) != 3 {
		t.Fatalf("LinkedIn evidence = %d, want 3 (2 Brave + 1 unique Serper): %+v", len(liEvidence), liEvidence)
	}
	urls := map[string]bool{}
	for _, e := range liEvidence {
		urls[e.URL] = true
		if e.Module != "web" || e.Kind != "mention" || e.Label != "LinkedIn profile (web search)" || e.Confidence != models.ConfidenceLow {
			t.Errorf("LinkedIn evidence metadata wrong: %+v", e)
		}
		if e.Attributes.Verification != "search" || e.Attributes.Query != "luna" || e.Attributes.Domain != "linkedin.com" {
			t.Errorf("LinkedIn evidence attrs wrong: %+v", e.Attributes)
		}
		if e.Metadata["discovery"] != "linkedin_site_search" || e.Metadata["query"] != liQuery {
			t.Errorf("LinkedIn evidence metadata = %v", e.Metadata)
		}
		if strings.ContainsAny(e.URL, "?") || strings.HasPrefix(e.URL, "http://") {
			t.Errorf("LinkedIn URL not normalized: %q", e.URL)
		}
	}
	for _, want := range []string{"https://www.linkedin.com/in/luna-example-123", "https://www.linkedin.com/in/luna-br", "https://www.linkedin.com/in/luna-second"} {
		if !urls[want] {
			t.Errorf("missing normalized LinkedIn URL %q in %v", want, urls)
		}
	}
	var liRun *models.SourceRun
	for i := range res.Sources {
		if res.Sources[i].Source == "linkedin" {
			liRun = &res.Sources[i]
		}
	}
	if liRun == nil || liRun.Status != "ok" || liRun.Results != 3 {
		t.Errorf("LinkedIn source run = %+v", liRun)
	}
	notes := strings.Join(res.Notes, " | ")
	if !strings.Contains(notes, "3 LinkedIn profile URL(s)") {
		t.Errorf("notes missing LinkedIn summary: %s", notes)
	}
}

func TestWebLinkedInSearchPersonAndEmailScopes(t *testing.T) {
	cfg := config.Default()
	cfg.Sources.Web.MaxResults = 5
	ctx := context.Background()
	var queries []string
	sx := &fakeSearcher{name: "searxng", fn: func(q string, limit int) ([]collectors.SearchResult, error) {
		queries = append(queries, q)
		return nil, nil
	}}
	m := NewWithProviders(cfg, []collectors.Searcher{sx})
	res, err := m.Collect(ctx, models.Target{Type: models.TargetPerson, Value: "Luna Example", Origin: models.OriginPrimary}, models.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(queries) != 2 || queries[1] != `site:linkedin.com/in "Luna Example"` {
		t.Errorf("person queries = %v", queries)
	}
	foundEmpty := false
	for _, s := range res.Sources {
		if s.Source == "linkedin" && s.Status == "empty" {
			foundEmpty = true
		}
	}
	if !foundEmpty {
		t.Errorf("expected empty linkedin source run for person search: %+v", res.Sources)
	}

	queries = nil
	res, err = m.Collect(ctx, models.Target{Type: models.TargetEmail, Value: "user@example.com", Origin: models.OriginPrimary}, models.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(queries) != 1 || queries[0] != `"user@example.com"` {
		t.Errorf("email should not trigger LinkedIn site search: %v", queries)
	}
	for _, s := range res.Sources {
		if s.Source == "linkedin" {
			t.Errorf("unexpected LinkedIn source for email: %+v", s)
		}
	}
}

func TestWebLinkedInSearchRequiresSiteSearchProvider(t *testing.T) {
	cfg := config.Default()
	cfg.Sources.Web.MaxResults = 5
	ddg := &fakeSearcher{name: "duckduckgo", results: []collectors.SearchResult{{Title: "Hit", URL: "https://hit.example"}}}
	m := NewWithProviders(cfg, []collectors.Searcher{ddg})
	res, err := m.Collect(context.Background(), models.Target{Type: models.TargetUsername, Value: "luna"}, models.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(ddg.queries) != 1 {
		t.Errorf("DDG should not receive site query: %v", ddg.queries)
	}
	for _, s := range res.Sources {
		if s.Source == "linkedin" {
			t.Errorf("unexpected linkedin source without eligible provider: %+v", s)
		}
	}
	if !strings.Contains(strings.Join(res.Notes, " "), "requires Brave, Serper or SearXNG") {
		t.Errorf("missing LinkedIn provider note: %v", res.Notes)
	}
}

func TestWebMissingKeysAndNoProviders(t *testing.T) {
	cfg := config.Default()
	cfg.Sources.Web.DuckDuckGo = false
	cfg.Sources.Web.HackerNews = false
	cfg.Sources.Web.Brave = true
	cfg.Sources.Web.Serper = true
	client := collectors.NewClient(nil, 0, 0)
	m, err := New(cfg, client)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.entries) != 2 {
		t.Fatalf("entries = %d", len(m.entries))
	}
	res, err := m.Collect(context.Background(), models.Target{Type: models.TargetUsername, Value: "luna"}, models.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Evidence) != 0 || len(res.Sources) != 2 {
		t.Fatalf("result = %+v", res)
	}
	for _, s := range res.Sources {
		if s.Status != "skipped" || !strings.Contains(s.Note, "not configured") {
			t.Errorf("missing-key source = %+v", s)
		}
	}

	cfg2 := config.Default()
	cfg2.Sources.Web.DuckDuckGo = false
	cfg2.Sources.Web.HackerNews = false
	m2, _ := New(cfg2, client)
	res, err = m2.Collect(context.Background(), models.Target{Type: models.TargetUsername, Value: "luna"}, models.RunOptions{})
	if err != nil || len(res.Evidence) != 0 || len(res.Sources) != 0 || len(res.Notes) == 0 {
		t.Errorf("no-provider result = %+v err=%v", res, err)
	}
	if _, err := m2.Collect(context.Background(), models.Target{Type: models.TargetUsername, Value: "  "}, models.RunOptions{}); err == nil {
		t.Error("expected empty query error")
	}
}
