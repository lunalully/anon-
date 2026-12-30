package person

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lunalully/anon-/internal/collectors"
	"github.com/lunalully/anon-/internal/config"
	"github.com/lunalully/anon-/pkg/models"
)

func newPersonTestModule(t *testing.T) (*Module, *httptest.Server, *httptest.Server) {
	t.Helper()
	wikiMux := http.NewServeMux()
	wikiMux.HandleFunc("/w/api.php", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("action") {
		case "query":
			if r.URL.Query().Get("list") != "search" {
				t.Errorf("unexpected wikipedia list=%q", r.URL.Query().Get("list"))
			}
			_, _ = w.Write([]byte(`{"query":{"search":[
				{"title":"Linus Torvalds","snippet":"<span class=\"searchmatch\">Linus</span> <b>Torvalds</b> is a software engineer","timestamp":"2026-01-01T00:00:00Z","pageid":1,"wordcount":500},
				{"title":"Linux","snippet":"Linux kernel","timestamp":"2026-01-01T00:00:00Z","pageid":2,"wordcount":900}
			]}}`))
		case "wbsearchentities":
			_, _ = w.Write([]byte(`{"search":[
				{"id":"Q34253","label":"Linus Torvalds","description":"Finnish-American software engineer","concepturi":"http://www.wikidata.org/entity/Q34253","match":{"type":"label","language":"en","text":"Linus Torvalds"}},
				{"id":"Q999","label":"Linus (disambiguation)","description":"Wikimedia disambiguation page","concepturi":"http://www.wikidata.org/entity/Q999","match":{"type":"label","language":"en","text":"Linus"}}
			]}`))
		default:
			w.WriteHeader(400)
		}
	})
	wikiSrv := httptest.NewServer(wikiMux)

	ghMux := http.NewServeMux()
	ghMux.HandleFunc("/search/users", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != `"Linus Torvalds" in:name` {
			t.Errorf("github search q = %q", r.URL.Query().Get("q"))
		}
		_, _ = w.Write([]byte(`{"total_count":4,"items":[
			{"login":"alice"},{"login":"bob"},{"login":"carol"},{"login":"dave"}
		]}`))
	})
	ghMux.HandleFunc("/users/alice", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"login":"alice","html_url":"https://github.com/alice","name":"Linus Torvalds","blog":"https://linus.example","bio":"Kernel hacker https://linus.example/about","followers":100,"public_repos":7,"created_at":"2015-01-01T00:00:00Z"}`))
	})
	ghMux.HandleFunc("/users/bob", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"login":"bob","html_url":"https://github.com/bob","name":"Bob Unrelated","bio":"Not a match"}`))
	})
	ghMux.HandleFunc("/users/carol", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"login":"carol","html_url":"https://github.com/carol","name":"Torvalds Linus","bio":"Reordered name"}`))
	})
	ghMux.HandleFunc("/users/dave", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) })
	ghSrv := httptest.NewServer(ghMux)

	cfg := config.Default()
	client := collectors.NewClient(nil, time.Hour, 3*time.Second)
	client.Limiter = collectors.NewHostLimiter(8, 0)
	gh := collectors.NewGitHubClient(client, "", ghSrv.URL)
	m := NewWithDeps(cfg, client, gh)
	m.wikipediaBase = wikiSrv.URL
	m.wikidataBase = wikiSrv.URL
	return m, wikiSrv, ghSrv
}

func TestPersonCollectPrimary(t *testing.T) {
	m, wikiSrv, ghSrv := newPersonTestModule(t)
	defer wikiSrv.Close()
	defer ghSrv.Close()
	res, err := m.Collect(context.Background(), models.Target{Type: models.TargetPerson, Value: " Linus   Torvalds ", Origin: models.OriginPrimary}, models.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Evidence) != 6 {
		t.Fatalf("evidence = %d: %+v", len(res.Evidence), res.Evidence)
	}
	if len(res.Sources) != 3 {
		t.Fatalf("sources = %d", len(res.Sources))
	}
	wiki, wikidata, candidates := 0, 0, 0
	byVal := map[string]models.Evidence{}
	for _, e := range res.Evidence {
		byVal[e.Source+":"+e.Value] = e
		switch e.Source {
		case "wikipedia":
			wiki++
		case "wikidata":
			wikidata++
		case "github":
			candidates++
			if e.Kind != "profile_candidate" || !e.Attributes.Candidate || e.Attributes.QueryOrigin != models.OriginNameSearch {
				t.Errorf("candidate attrs wrong: %+v", e)
			}
		}
	}
	if wiki != 2 || wikidata != 2 || candidates != 2 {
		t.Fatalf("counts wiki=%d wikidata=%d candidates=%d", wiki, wikidata, candidates)
	}
	exact := byVal["wikipedia:Linus Torvalds"]
	if exact.Confidence != models.ConfidenceMedium || exact.URL != "https://en.wikipedia.org/wiki/Linus_Torvalds" || !strings.Contains(exact.Snippet, "software engineer") || strings.Contains(exact.Snippet, "<span") {
		t.Errorf("wikipedia exact evidence = %+v", exact)
	}
	other := byVal["wikipedia:Linux"]
	if other.Confidence != models.ConfidenceLow {
		t.Errorf("non-exact wikipedia confidence = %s", other.Confidence)
	}
	wde := byVal["wikidata:Linus Torvalds (Q34253)"]
	if wde.Confidence != models.ConfidenceMedium || wde.URL != "http://www.wikidata.org/entity/Q34253" || wde.Snippet != "Finnish-American software engineer" || wde.Attributes.EntityID != "Q34253" {
		t.Errorf("wikidata evidence = %+v", wde)
	}
	alice := byVal["github:alice"]
	if alice.URL != "https://github.com/alice" || alice.Confidence != models.ConfidenceMedium || alice.Attributes.DisplayName != "Linus Torvalds" || alice.Attributes.Website != "https://linus.example" || len(alice.Attributes.Links) != 2 {
		t.Errorf("alice candidate = %+v", alice)
	}
	if _, ok := byVal["github:bob"]; ok {
		t.Error("unrelated GitHub user bob should have been filtered")
	}
	if _, ok := byVal["github:dave"]; ok {
		t.Error("404 user dave should have been skipped")
	}
	if carol, ok := byVal["github:carol"]; !ok || carol.Confidence != models.ConfidenceMedium {
		t.Errorf("reordered-name candidate carol missing/wrong: %+v", carol)
	}
}

func TestPersonVariantSkipsGitHubSearch(t *testing.T) {
	m, wikiSrv, ghSrv := newPersonTestModule(t)
	defer wikiSrv.Close()
	defer ghSrv.Close()
	res, err := m.Collect(context.Background(), models.Target{Type: models.TargetPerson, Value: "L. Torvalds", Origin: models.OriginNameVariant}, models.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range res.Evidence {
		if e.Source == "github" {
			t.Errorf("variant task should not run GitHub user search: %+v", e)
		}
		if e.Attributes.QueryOrigin != models.OriginNameVariant {
			t.Errorf("variant origin not propagated: %+v", e.Attributes)
		}
	}
	skipped := false
	for _, s := range res.Sources {
		if s.Source == "github_users" && s.Status == "skipped" {
			skipped = true
		}
	}
	if !skipped {
		t.Errorf("github_users skip not recorded: %+v", res.Sources)
	}
}

func TestPersonDisabledSourcesAndErrors(t *testing.T) {
	m, wikiSrv, ghSrv := newPersonTestModule(t)
	defer wikiSrv.Close()
	defer ghSrv.Close()
	ctx := context.Background()
	m.cfg.Sources.Person.Wikipedia = false
	m.cfg.Sources.Person.Wikidata = false
	m.cfg.Sources.Person.GitHubUsers = false
	res, err := m.Collect(ctx, models.Target{Type: models.TargetPerson, Value: "Linus Torvalds"}, models.RunOptions{})
	if err != nil || len(res.Evidence) != 0 || len(res.Sources) != 3 {
		t.Fatalf("all-disabled result = %+v err=%v", res, err)
	}
	for _, s := range res.Sources {
		if s.Status != "skipped" {
			t.Errorf("source %s = %s, want skipped", s.Source, s.Status)
		}
	}

	// Error mapping: Wikipedia 429 and GitHub rate-limited.
	limited := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/search/users") || strings.HasPrefix(r.URL.Path, "/users/") {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(403)
			return
		}
		w.WriteHeader(429)
	}))
	defer limited.Close()
	cfg := config.Default()
	client := collectors.NewClient(nil, time.Hour, 3*time.Second)
	client.Limiter = collectors.NewHostLimiter(8, 0)
	m2 := NewWithDeps(cfg, client, collectors.NewGitHubClient(client, "", limited.URL))
	m2.wikipediaBase = limited.URL
	m2.wikidataBase = limited.URL
	res, err = m2.Collect(ctx, models.Target{Type: models.TargetPerson, Value: "Linus Torvalds", Origin: models.OriginPrimary}, models.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	st := map[string]string{}
	for _, s := range res.Sources {
		st[s.Source] = s.Status
	}
	if st["wikipedia"] != "rate_limited" || st["wikidata"] != "rate_limited" || st["github_users"] != "rate_limited" {
		t.Errorf("error statuses = %v", st)
	}
	if _, err := m2.Collect(ctx, models.Target{Type: models.TargetUsername, Value: "x"}, models.RunOptions{}); err == nil {
		t.Error("expected target type error")
	}
}

func TestNameMatch(t *testing.T) {
	cases := []struct {
		query, display, login string
		matched, exact        bool
	}{
		{"Linus Torvalds", "Linus Torvalds", "x", true, true},
		{"Linus Torvalds", "Torvalds Linus", "x", true, true},
		{"Linus Torvalds", "Linus", "x", false, false},
		{"Linus Torvalds", "Linus Maria Torvalds", "x", true, false},
		{"Linus Torvalds", "Linus Torvalds Extra One Two Three", "x", false, false},
		{"Linus Torvalds", "Bob Unrelated", "x", false, false},
		{"Luna", "Luna", "x", true, true},
		{"Luna", "Luna Example", "x", false, false},
		{"Luna", "", "luna", true, false},
		{"Luna", "", "someone", false, false},
		{"", "Luna", "luna", false, false},
	}
	for _, c := range cases {
		matched, exact := NameMatch(c.query, c.display, c.login)
		if matched != c.matched || exact != c.exact {
			t.Errorf("NameMatch(%q, %q, %q) = (%v,%v), want (%v,%v)", c.query, c.display, c.login, matched, exact, c.matched, c.exact)
		}
	}
}
