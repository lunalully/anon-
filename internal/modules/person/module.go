// Package person implements person-name intelligence across encyclopedic
// knowledge bases and GitHub's public user search. Same-name results are
// treated as candidate mentions, never as confirmed identities.
package person

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lunalully/anon-/internal/collectors"
	"github.com/lunalully/anon-/internal/config"
	"github.com/lunalully/anon-/internal/core"
	"github.com/lunalully/anon-/internal/normalizer"
	"github.com/lunalully/anon-/internal/parser"
	"github.com/lunalully/anon-/pkg/helpers"
	"github.com/lunalully/anon-/pkg/models"
)

// Module searches public name indexes and GitHub users for a person name.
type Module struct {
	cfg    *config.Config
	client *collectors.Client
	gh     *collectors.GitHubClient

	// Test endpoint overrides; empty selects the public services.
	wikipediaBase string
	wikidataBase  string
}

var _ core.Collector = (*Module)(nil)

var wikiLangRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,15}$`)

// New constructs the person module.
func New(cfg *config.Config, client *collectors.Client) (*Module, error) {
	if cfg == nil || client == nil {
		return nil, errors.New("person: config and HTTP client are required")
	}
	return &Module{
		cfg: cfg, client: client,
		gh: collectors.NewGitHubClient(client, cfg.APIKeys.GitHub, ""),
	}, nil
}

// NewWithDeps allows tests to inject a GitHub client.
func NewWithDeps(cfg *config.Config, client *collectors.Client, gh *collectors.GitHubClient) *Module {
	return &Module{cfg: cfg, client: client, gh: gh}
}

// Info implements core.Collector.
func (m *Module) Info() models.ModuleInfo {
	return models.ModuleInfo{
		ID:          "person",
		Name:        "Person Intelligence",
		Description: "Searches Wikipedia, Wikidata and GitHub public user search for a person name or name variant. Results are candidates and mentions, not identity confirmations.",
		Version:     "1.0.0",
		Sources: []string{
			"Wikipedia search API",
			"Wikidata wbsearchentities API",
			"GitHub user search API (primary name only)",
		},
		Capabilities: []string{
			"name matching with diacritic folding and reordering awareness",
			"encyclopedic mention discovery",
			"GitHub candidate profiles for manual review",
			"explicit common-name ambiguity warnings",
		},
		RequiresAuth: false,
		Enabled:      m.cfg.Modules.Person.Enabled,
	}
}

type sourceResult struct {
	name     string
	evidence []models.Evidence
	run      models.SourceRun
}

// Collect implements core.Collector.
func (m *Module) Collect(ctx context.Context, target models.Target, opts models.RunOptions) (*models.ModuleResult, error) {
	if target.Type != models.TargetPerson {
		return nil, fmt.Errorf("person module requires a person target (got %s)", target.Type)
	}
	name := normalizer.CleanPersonName(target.Value)
	if name == "" {
		return nil, errors.New("person module: empty name")
	}
	res := &models.ModuleResult{}
	type job struct {
		name string
		fn   func(context.Context, string, string, string) sourceResult
	}
	jobs := []job{
		{"wikipedia", m.searchWikipedia},
		{"wikidata", m.searchWikidata},
		{"github_users", m.searchGitHubUsers},
	}
	limit := m.cfg.Modules.Person.MaxConcurrency
	if limit < 1 {
		limit = 1
	}
	sem := make(chan struct{}, limit)
	results := make([]sourceResult, len(jobs))
	done := make(chan int, len(jobs))
	var wg sync.WaitGroup
	for i, j := range jobs {
		i, j := i, j
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			results[i] = j.fn(ctx, name, target.Origin, name)
			done <- i
		}()
	}
	allDone := make(chan struct{})
	go func() {
		finished := 0
		totalHits := 0
		for idx := range done {
			finished++
			r := results[idx]
			totalHits += len(r.evidence)
			status := r.run.Status
			if status == "" {
				status = "ok"
			}
			core.EmitProgress(ctx, models.ProgressEvent{
				Type: "source", Source: r.name, Stage: "person", Status: status,
				Completed: finished, Total: len(jobs), Results: totalHits, Sources: finished,
			})
		}
		close(allDone)
	}()
	wg.Wait()
	close(done)
	<-allDone

	for _, r := range results {
		if r.run.Source != "" {
			res.Sources = append(res.Sources, r.run)
		}
		res.Evidence = append(res.Evidence, r.evidence...)
	}
	sort.SliceStable(res.Evidence, func(i, j int) bool {
		if res.Evidence[i].Source != res.Evidence[j].Source {
			return res.Evidence[i].Source < res.Evidence[j].Source
		}
		return strings.ToLower(res.Evidence[i].Value) < strings.ToLower(res.Evidence[j].Value)
	})
	res.Notes = append(res.Notes,
		fmt.Sprintf("Collected %d candidate mention(s) for name %q. Same-name results are common; none is treated as a confirmed identity.", len(res.Evidence), name),
	)
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	return res, nil
}

func (m *Module) wikiLang() string {
	lang := strings.ToLower(strings.TrimSpace(m.cfg.Sources.Person.WikipediaLang))
	if !wikiLangRe.MatchString(lang) {
		return "en"
	}
	return lang
}

func (m *Module) searchWikipedia(ctx context.Context, name, origin, queryValue string) sourceResult {
	if !m.cfg.Sources.Person.Wikipedia {
		return sourceResult{name: "wikipedia", run: models.SourceRun{Source: "wikipedia", Status: "skipped", Note: "disabled in configuration"}}
	}
	lang := m.wikiLang()
	base := strings.TrimRight(m.wikipediaBase, "/")
	if base == "" {
		base = "https://" + lang + ".wikipedia.org"
	}
	limit := m.cfg.Sources.Person.MaxSearchHits
	if limit <= 0 || limit > 20 {
		limit = 10
	}
	q := url.Values{}
	q.Set("action", "query")
	q.Set("list", "search")
	q.Set("srsearch", name)
	q.Set("srlimit", fmt.Sprintf("%d", limit))
	q.Set("format", "json")
	rawURL := base + "/w/api.php?" + q.Encode()
	var payload struct {
		Query struct {
			Search []struct {
				Title     string `json:"title"`
				Snippet   string `json:"snippet"`
				Timestamp string `json:"timestamp"`
				PageID    int64  `json:"pageid"`
				Size      int64  `json:"size"`
				WordCount int64  `json:"wordcount"`
			} `json:"search"`
		} `json:"query"`
	}
	resp, err := m.client.DoJSON(ctx, http.MethodGet, rawURL, nil, nil, &payload)
	if err != nil {
		return sourceResult{name: "wikipedia", run: httpFailure("wikipedia", resp, err)}
	}
	if len(payload.Query.Search) == 0 {
		return sourceResult{name: "wikipedia", run: models.SourceRun{Source: "wikipedia", Status: "not_found", Note: "no articles returned"}}
	}
	targetNorm := normalizer.NormalizeName(name)
	now := time.Now().UTC()
	evs := make([]models.Evidence, 0, len(payload.Query.Search))
	for _, hit := range payload.Query.Search {
		title := strings.TrimSpace(hit.Title)
		if title == "" {
			continue
		}
		articleURL := "https://" + lang + ".wikipedia.org/wiki/" + url.PathEscape(strings.ReplaceAll(title, " ", "_"))
		baseTitle := title
		if i := strings.Index(baseTitle, " ("); i > 0 {
			baseTitle = baseTitle[:i]
		}
		exact := normalizer.NormalizeName(baseTitle) == targetNorm && targetNorm != ""
		conf := models.ConfidenceLow
		reason := "Wikipedia search returned this article for the name query"
		if exact {
			conf = models.ConfidenceMedium
			reason = "Wikipedia search returned an article whose title matches the queried name exactly (may still describe a different person)"
		}
		evs = append(evs, models.Evidence{
			Module: "person", Source: "wikipedia", Kind: "mention", Label: "Wikipedia article",
			Value: title, URL: articleURL, Snippet: helpers.Truncate(parser.StripHTML(hit.Snippet), 300),
			CollectedAt: now, Confidence: conf, Reasons: []string{reason},
			Notes: "Encyclopedic mention; same-name articles do not establish that the subject is the investigation target.",
			Attributes: models.EvidenceAttributes{
				Query: queryValue, QueryOrigin: origin, DisplayName: title, Website: articleURL,
				Domain: helpers.HostFromURL(articleURL), EntityID: fmt.Sprintf("page:%d", hit.PageID), Verification: "search",
			},
			Metadata: map[string]string{
				"language": lang, "page_id": fmt.Sprintf("%d", hit.PageID),
				"word_count": fmt.Sprintf("%d", hit.WordCount), "timestamp": hit.Timestamp,
			},
		})
	}
	return sourceResult{
		name: "wikipedia", evidence: evs,
		run: models.SourceRun{Source: "wikipedia", Status: "ok", Results: len(evs), Note: fmt.Sprintf("%d article(s) returned", len(evs))},
	}
}

func (m *Module) searchWikidata(ctx context.Context, name, origin, queryValue string) sourceResult {
	if !m.cfg.Sources.Person.Wikidata {
		return sourceResult{name: "wikidata", run: models.SourceRun{Source: "wikidata", Status: "skipped", Note: "disabled in configuration"}}
	}
	lang := m.wikiLang()
	base := strings.TrimRight(m.wikidataBase, "/")
	if base == "" {
		base = "https://www.wikidata.org"
	}
	limit := m.cfg.Sources.Person.MaxCandidates
	if limit <= 0 || limit > 20 {
		limit = 5
	}
	q := url.Values{}
	q.Set("action", "wbsearchentities")
	q.Set("search", name)
	q.Set("language", lang)
	q.Set("uselang", lang)
	q.Set("limit", fmt.Sprintf("%d", limit))
	q.Set("format", "json")
	rawURL := base + "/w/api.php?" + q.Encode()
	var payload struct {
		Search []struct {
			ID          string `json:"id"`
			Label       string `json:"label"`
			Description string `json:"description"`
			ConceptURI  string `json:"concepturi"`
			Match       struct {
				Type     string `json:"type"`
				Language string `json:"language"`
				Text     string `json:"text"`
			} `json:"match"`
		} `json:"search"`
	}
	resp, err := m.client.DoJSON(ctx, http.MethodGet, rawURL, nil, nil, &payload)
	if err != nil {
		return sourceResult{name: "wikidata", run: httpFailure("wikidata", resp, err)}
	}
	if len(payload.Search) == 0 {
		return sourceResult{name: "wikidata", run: models.SourceRun{Source: "wikidata", Status: "not_found", Note: "no entities returned"}}
	}
	targetNorm := normalizer.NormalizeName(name)
	now := time.Now().UTC()
	evs := make([]models.Evidence, 0, len(payload.Search))
	for _, hit := range payload.Search {
		label := strings.TrimSpace(hit.Label)
		if hit.ID == "" {
			continue
		}
		entityURL := "https://www.wikidata.org/wiki/" + url.PathEscape(hit.ID)
		if abs, ok := helpers.AbsoluteHTTPURL(hit.ConceptURI); ok {
			entityURL = abs
		}
		exact := targetNorm != "" && normalizer.NormalizeName(label) == targetNorm
		conf := models.ConfidenceLow
		reason := "Wikidata entity search returned this item for the name query"
		if exact {
			conf = models.ConfidenceMedium
			reason = "Wikidata entity label matches the queried name exactly (may still describe a different person)"
		}
		value := label
		if value == "" {
			value = hit.ID
		}
		evs = append(evs, models.Evidence{
			Module: "person", Source: "wikidata", Kind: "mention", Label: "Wikidata entity",
			Value: value + " (" + hit.ID + ")", URL: entityURL,
			Snippet: helpers.Truncate(hit.Description, 240), CollectedAt: now,
			Confidence: conf, Reasons: []string{reason},
			Notes: "Structured knowledge-base entity; the label may be shared by multiple people.",
			Attributes: models.EvidenceAttributes{
				Query: queryValue, QueryOrigin: origin, DisplayName: label, Website: entityURL,
				Domain: "www.wikidata.org", EntityID: hit.ID, Verification: "search",
			},
			Metadata: map[string]string{
				"language": lang, "entity_id": hit.ID, "description": hit.Description,
				"match_type": hit.Match.Type, "match_text": hit.Match.Text,
			},
		})
	}
	return sourceResult{
		name: "wikidata", evidence: evs,
		run: models.SourceRun{Source: "wikidata", Status: "ok", Results: len(evs), Note: fmt.Sprintf("%d entity/entities returned", len(evs))},
	}
}

func (m *Module) searchGitHubUsers(ctx context.Context, name, origin, queryValue string) sourceResult {
	if !m.cfg.Sources.Person.GitHubUsers {
		return sourceResult{name: "github_users", run: models.SourceRun{Source: "github_users", Status: "skipped", Note: "disabled in configuration"}}
	}
	if origin != models.OriginPrimary {
		return sourceResult{name: "github_users", run: models.SourceRun{Source: "github_users", Status: "skipped", Note: "GitHub user search runs once on the primary name to conserve API quota"}}
	}
	limit := m.cfg.Sources.Person.MaxCandidates
	if limit <= 0 {
		limit = 5
	}
	query := `"` + strings.ReplaceAll(name, `"`, "") + `" in:name`
	users, total, err := m.gh.SearchUsers(ctx, query, limit)
	if err != nil {
		return sourceResult{name: "github_users", run: gitHubFailure("github_users", err)}
	}
	if len(users) == 0 {
		return sourceResult{name: "github_users", run: models.SourceRun{Source: "github_users", Status: "not_found", Note: "no GitHub users matched the name query"}}
	}
	now := time.Now().UTC()
	evs := []models.Evidence{}
	for _, u := range users {
		if u.Login == "" {
			continue
		}
		full, err := m.gh.GetUser(ctx, u.Login)
		if err != nil {
			var rl *collectors.GitHubRateLimitError
			if errors.As(err, &rl) {
				return sourceResult{name: "github_users", evidence: evs, run: models.SourceRun{Source: "github_users", Status: "rate_limited", Results: len(evs), Note: rl.Error()}}
			}
			continue
		}
		matched, exact := NameMatch(name, full.Name, full.Login)
		if !matched {
			// A GitHub user-search hit can match the login or another field;
			// only keep candidates whose display name overlaps the target name.
			continue
		}
		profileURL := full.HTMLURL
		if profileURL == "" {
			profileURL = "https://github.com/" + url.PathEscape(full.Login)
		}
		links := []string{}
		if abs, ok := helpers.AbsoluteHTTPURL(full.Blog); ok {
			links = append(links, abs)
		}
		links = append(links, parser.ExtractURLs(full.Bio)...)
		links = helpers.UniqueStrings(links)
		website := ""
		if len(links) > 0 {
			website = links[0]
		}
		conf := models.ConfidenceLow
		reason := "GitHub user search returned this profile and its display name shares tokens with the queried name"
		if exact {
			conf = models.ConfidenceMedium
			reason = "GitHub user search returned this profile and its display name matches the queried name"
		}
		evs = append(evs, models.Evidence{
			Module: "person", Source: "github", Kind: "profile_candidate", Label: "GitHub profile (candidate)",
			Value: full.Login, URL: profileURL, Snippet: helpers.Truncate(full.Bio, 300),
			CollectedAt: now, Confidence: conf, Reasons: []string{reason},
			Notes: "Candidate only: a matching display name does not establish identity. Review the profile and corroborate independently.",
			Attributes: models.EvidenceAttributes{
				Query: queryValue, QueryOrigin: models.OriginNameSearch, Username: full.Login,
				DisplayName: strings.TrimSpace(full.Name), Bio: helpers.Truncate(full.Bio, 500),
				Website: website, Links: links, Location: full.Location, Company: full.Company,
				PublicEmail: strings.ToLower(strings.TrimSpace(full.Email)),
				ProfileURL:  profileURL, Verification: "api", Candidate: true,
			},
			Metadata: map[string]string{
				"followers": fmt.Sprintf("%d", full.Followers), "public_repos": fmt.Sprintf("%d", full.PublicRepos),
				"created_at": full.CreatedAt,
			},
		})
	}
	if len(evs) == 0 {
		return sourceResult{name: "github_users", run: models.SourceRun{Source: "github_users", Status: "empty", Note: fmt.Sprintf("%d search hit(s), none with a matching display name", len(users))}}
	}
	note := fmt.Sprintf("%d candidate profile(s) retained from %d search hit(s)", len(evs), len(users))
	if total > len(users) {
		note += fmt.Sprintf(" (search total: %d)", total)
	}
	return sourceResult{
		name: "github_users", evidence: evs,
		run: models.SourceRun{Source: "github_users", Status: "ok", Results: len(evs), Note: note},
	}
}

// NameMatch decides whether a display name is similar enough to a queried
// name to retain as a candidate. It returns matched and exact (normalized
// equality, including reordered tokens).
func NameMatch(query, display, login string) (matched, exact bool) {
	q := normalizer.NameTokens(query)
	d := normalizer.NameTokens(display)
	if len(q) == 0 {
		return false, false
	}
	if len(d) == 0 {
		// Fall back to login only for a single-token query and exact login equality.
		if len(q) == 1 && strings.EqualFold(normalizer.Fold(login), q[0]) {
			return true, false
		}
		return false, false
	}
	if strings.Join(q, " ") == strings.Join(d, " ") {
		return true, true
	}
	// Reordered exact tokens (for example "Example Luna" vs "Luna Example").
	if len(q) == len(d) {
		qs := append([]string(nil), q...)
		ds := append([]string(nil), d...)
		sort.Strings(qs)
		sort.Strings(ds)
		if strings.Join(qs, " ") == strings.Join(ds, " ") {
			return true, true
		}
	}
	if len(q) == 1 {
		return false, false
	}
	// All query tokens must appear in the display name, and the display name
	// must not introduce many unrelated tokens.
	hasAll := true
	for _, t := range q {
		found := false
		for _, dt := range d {
			if t == dt {
				found = true
				break
			}
		}
		if !found {
			hasAll = false
			break
		}
	}
	if hasAll && len(d) <= len(q)+2 {
		return true, false
	}
	return false, false
}

func httpFailure(source string, resp *collectors.Response, err error) models.SourceRun {
	status := collectors.StatusCode(err)
	if resp != nil {
		status = resp.Status
	}
	switch {
	case collectors.IsNotFound(err):
		return models.SourceRun{Source: source, Status: "not_found", Note: "not found"}
	case status == http.StatusTooManyRequests:
		return models.SourceRun{Source: source, Status: "rate_limited", Note: "upstream rate limit (HTTP 429)"}
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return models.SourceRun{Source: source, Status: "blocked", Note: fmt.Sprintf("upstream refused request (HTTP %d)", status)}
	}
	return models.SourceRun{Source: source, Status: "error", Note: helpers.Truncate(err.Error(), 180)}
}

func gitHubFailure(source string, err error) models.SourceRun {
	if errors.Is(err, collectors.ErrGitHubNotFound) {
		return models.SourceRun{Source: source, Status: "not_found", Note: "not found"}
	}
	var rl *collectors.GitHubRateLimitError
	if errors.As(err, &rl) {
		return models.SourceRun{Source: source, Status: "rate_limited", Note: rl.Error()}
	}
	code := collectors.StatusCode(err)
	switch code {
	case http.StatusUnauthorized, http.StatusForbidden:
		return models.SourceRun{Source: source, Status: "blocked", Note: helpers.Truncate(err.Error(), 160)}
	case http.StatusTooManyRequests:
		return models.SourceRun{Source: source, Status: "rate_limited", Note: "GitHub API rate limit reached (HTTP 429)"}
	}
	return models.SourceRun{Source: source, Status: "error", Note: helpers.Truncate(err.Error(), 180)}
}
