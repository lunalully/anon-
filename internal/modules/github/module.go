// Package github implements GitHub intelligence through the official REST API.
package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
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

// Module collects public GitHub profile, repository, organization and activity
// evidence using a token when configured (higher rate limits).
type Module struct {
	cfg *config.Config
	gh  *collectors.GitHubClient
}

var _ core.Collector = (*Module)(nil)

// New constructs the GitHub module.
func New(cfg *config.Config, httpClient *collectors.Client) (*Module, error) {
	if cfg == nil || httpClient == nil {
		return nil, errors.New("github: config and HTTP client are required")
	}
	return &Module{cfg: cfg, gh: collectors.NewGitHubClient(httpClient, cfg.APIKeys.GitHub, "")}, nil
}

// NewWithClient allows tests to inject a GitHub client pointing at a fake API.
func NewWithClient(cfg *config.Config, gh *collectors.GitHubClient) *Module {
	return &Module{cfg: cfg, gh: gh}
}

// Info implements core.Collector.
func (m *Module) Info() models.ModuleInfo {
	return models.ModuleInfo{
		ID:          "github",
		Name:        "GitHub Intelligence",
		Description: "Collects a public GitHub profile, owned repositories, organizations and recent public activity through the official REST API.",
		Version:     "1.0.0",
		Sources:     []string{"GitHub REST API (api.github.com)"},
		Capabilities: []string{
			"profile, public email, bio and self-declared links",
			"owned public repositories (stars, languages, homepages)",
			"public organizations and recent public events (deep mode)",
			"optional token via api_keys.github or GITHUB_TOKEN",
		},
		RequiresAuth: false,
		Enabled:      m.cfg.Modules.GitHub.Enabled,
	}
}

func (m *Module) sourceFailure(section string, err error) models.SourceRun {
	src := "github:" + section
	if errors.Is(err, collectors.ErrGitHubNotFound) {
		return models.SourceRun{Source: src, Status: "not_found", Note: "no public data"}
	}
	var rl *collectors.GitHubRateLimitError
	if errors.As(err, &rl) {
		return models.SourceRun{Source: src, Status: "rate_limited", Note: rl.Error()}
	}
	code := collectors.StatusCode(err)
	switch code {
	case http.StatusUnauthorized, http.StatusForbidden:
		return models.SourceRun{Source: src, Status: "blocked", Note: helpers.Truncate(err.Error(), 160)}
	case http.StatusTooManyRequests:
		return models.SourceRun{Source: src, Status: "rate_limited", Note: "GitHub API rate limit reached (HTTP 429)"}
	}
	return models.SourceRun{Source: src, Status: "error", Note: helpers.Truncate(err.Error(), 180)}
}

func absURL(raw string) string {
	if abs, ok := helpers.AbsoluteHTTPURL(raw); ok {
		return abs
	}
	return ""
}

type sectionResult struct {
	Source   string
	Stage    string
	Evidence []models.Evidence
	Run      models.SourceRun
}

// Collect implements core.Collector.
func (m *Module) Collect(ctx context.Context, target models.Target, opts models.RunOptions) (*models.ModuleResult, error) {
	if target.Type != models.TargetUsername {
		return nil, fmt.Errorf("github module requires a username target (got %s)", target.Type)
	}
	login, err := normalizer.NormalizeUsername(target.Value)
	if err != nil {
		return nil, err
	}
	res := &models.ModuleResult{}
	user, err := m.gh.GetUser(ctx, login)
	if err != nil {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		sr := m.sourceFailure("profile", err)
		res.Sources = append(res.Sources, sr)
		res.Notes = append(res.Notes, fmt.Sprintf("GitHub profile @%s was not available (%s).", login, sr.Status))
		return res, nil
	}
	now := time.Now().UTC()

	profileURL := user.HTMLURL
	if profileURL == "" {
		profileURL = "https://github.com/" + url.PathEscape(user.Login)
	}
	links := []string{}
	if w := absURL(user.Blog); w != "" {
		links = append(links, w)
	}
	links = append(links, parser.ExtractURLs(user.Bio)...)
	if tw := strings.TrimSpace(user.TwitterUsername); tw != "" {
		links = append(links, "https://twitter.com/"+url.PathEscape(strings.TrimPrefix(tw, "@")))
	}
	links = helpers.UniqueStrings(links)
	website := ""
	if w := absURL(user.Blog); w != "" {
		website = w
	} else if len(links) > 0 {
		website = links[0]
	}
	publicEmail := strings.ToLower(strings.TrimSpace(user.Email))
	meta := map[string]string{
		"followers":    fmt.Sprintf("%d", user.Followers),
		"following":    fmt.Sprintf("%d", user.Following),
		"public_repos": fmt.Sprintf("%d", user.PublicRepos),
		"public_gists": fmt.Sprintf("%d", user.PublicGists),
		"html_url":     profileURL,
	}
	if user.CreatedAt != "" {
		meta["created_at"] = user.CreatedAt
	}
	if user.UpdatedAt != "" {
		meta["updated_at"] = user.UpdatedAt
	}
	if user.TwitterUsername != "" {
		meta["twitter_username"] = user.TwitterUsername
	}
	if user.Type != "" {
		meta["account_type"] = user.Type
	}
	verificationNote := "GitHub REST API returned a public account for the exact login"
	if m.gh.Token == "" {
		verificationNote += " (unauthenticated request)"
	}
	profileEv := models.Evidence{
		Module: "github", Source: "github", Kind: "profile", Label: "GitHub",
		Value: user.Login, URL: profileURL, Snippet: helpers.Truncate(user.Bio, 400),
		Confidence: models.ConfidenceHigh, CollectedAt: now,
		Reasons: []string{verificationNote},
		Notes:   "API-verified account presence. Profile fields are self-declared; account ownership is not established.",
		Attributes: models.EvidenceAttributes{
			Query: login, QueryOrigin: target.Origin, Username: user.Login,
			DisplayName: strings.TrimSpace(user.Name), Bio: helpers.Truncate(user.Bio, 600),
			Website: website, Links: links, Location: strings.TrimSpace(user.Location),
			Company: strings.TrimSpace(user.Company), PublicEmail: publicEmail,
			ProfileURL: profileURL, EntityID: profileURL, Verification: "api",
		},
		Metadata: meta,
	}
	res.Evidence = append(res.Evidence, profileEv)
	res.Sources = append(res.Sources, models.SourceRun{Source: "github:profile", Status: "ok", Results: 1, Note: "public account found"})

	sections := []func() sectionResult{
		func() sectionResult { return m.repoSection(ctx, login, target.Origin, user.Login) },
		func() sectionResult { return m.orgSection(ctx, login, target.Origin, user.Login) },
	}
	if opts.Deep {
		sections = append(sections, func() sectionResult { return m.eventSection(ctx, login, target.Origin, user.Login, profileURL) })
	}

	results := make([]sectionResult, len(sections))
	done := make(chan int, len(sections))
	var wg sync.WaitGroup
	for i, fn := range sections {
		i, fn := i, fn
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = fn()
			done <- i
		}()
	}
	go func() {
		finished := 0
		for idx := range done {
			finished++
			r := results[idx]
			core.EmitProgress(ctx, models.ProgressEvent{
				Type: "source", Source: "github", Stage: r.Stage, Status: r.Run.Status,
				Message: r.Source, Completed: finished, Total: len(sections),
				Results: len(r.Evidence), Sources: finished,
			})
		}
	}()
	wg.Wait()
	close(done)
	for _, r := range results {
		res.Sources = append(res.Sources, r.Run)
		res.Evidence = append(res.Evidence, r.Evidence...)
	}
	res.Notes = append(res.Notes, fmt.Sprintf("GitHub profile @%s verified via REST API; collected %d evidence item(s).", user.Login, len(res.Evidence)))
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	return res, nil
}

func (m *Module) repoSection(ctx context.Context, login, origin, apiLogin string) sectionResult {
	repos, err := m.gh.ListRepos(ctx, apiLogin, 100)
	if err != nil {
		return sectionResult{Source: "github:repositories", Stage: "repositories", Run: m.sourceFailure("repositories", err)}
	}
	filtered := make([]collectors.GitHubRepo, 0, len(repos))
	for _, r := range repos {
		if r.Fork && !m.cfg.Sources.GitHub.IncludeForks {
			continue
		}
		filtered = append(filtered, r)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		if filtered[i].StargazersCount != filtered[j].StargazersCount {
			return filtered[i].StargazersCount > filtered[j].StargazersCount
		}
		if filtered[i].PushedAt != filtered[j].PushedAt {
			return filtered[i].PushedAt > filtered[j].PushedAt
		}
		return strings.ToLower(filtered[i].FullName) < strings.ToLower(filtered[j].FullName)
	})
	limit := m.cfg.Sources.GitHub.MaxRepos
	if limit > 0 && len(filtered) > limit {
		filtered = filtered[:limit]
	}
	evs := make([]models.Evidence, 0, len(filtered))
	for _, r := range filtered {
		owner := login
		if parts := strings.SplitN(r.FullName, "/", 2); len(parts) == 2 {
			owner = parts[0]
		}
		repoURL := r.HTMLURL
		if repoURL == "" && r.FullName != "" {
			repoURL = "https://github.com/" + r.FullName
		}
		homepage := absURL(r.Homepage)
		links := []string{}
		if homepage != "" {
			links = append(links, homepage)
		}
		meta := map[string]string{
			"stars":    fmt.Sprintf("%d", r.StargazersCount),
			"forks":    fmt.Sprintf("%d", r.ForksCount),
			"fork":     fmt.Sprintf("%t", r.Fork),
			"archived": fmt.Sprintf("%t", r.Archived),
		}
		if r.Language != "" {
			meta["language"] = r.Language
		}
		if len(r.Topics) > 0 {
			meta["topics"] = strings.Join(r.Topics, ", ")
		}
		if r.PushedAt != "" {
			meta["pushed_at"] = r.PushedAt
		}
		evs = append(evs, models.Evidence{
			Module: "github", Source: "github", Kind: "repository", Label: "GitHub repository",
			Value: r.FullName, URL: repoURL, Snippet: helpers.Truncate(r.Description, 240),
			Confidence: models.ConfidenceHigh,
			Reasons:    []string{"GitHub API lists this public repository as owned by @" + apiLogin},
			Notes:      "Public repository metadata; no repository contents were cloned or scanned for secrets.",
			Attributes: models.EvidenceAttributes{
				Query: login, QueryOrigin: origin, Username: owner, DisplayName: r.Name,
				Website: homepage, Links: links, ProfileURL: repoURL, Verification: "api",
			},
			Metadata: meta,
		})
	}
	note := fmt.Sprintf("%d public repositor%s collected", len(evs), plural(len(evs), "y", "ies"))
	if len(evs) == 0 {
		note = "no owned public repositories to report"
	}
	return sectionResult{
		Source: "github:repositories", Stage: "repositories", Evidence: evs,
		Run: models.SourceRun{Source: "github:repositories", Status: "ok", Results: len(evs), Note: note},
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func (m *Module) orgSection(ctx context.Context, login, origin, apiLogin string) sectionResult {
	orgs, err := m.gh.ListOrgs(ctx, apiLogin)
	if err != nil {
		return sectionResult{Source: "github:organizations", Stage: "organizations", Run: m.sourceFailure("organizations", err)}
	}
	limit := m.cfg.Sources.GitHub.MaxOrgs
	if limit > 0 && len(orgs) > limit {
		orgs = orgs[:limit]
	}
	evs := make([]models.Evidence, 0, len(orgs))
	for _, o := range orgs {
		u := o.HTMLURL
		if u == "" {
			u = "https://github.com/" + url.PathEscape(o.Login)
		}
		evs = append(evs, models.Evidence{
			Module: "github", Source: "github", Kind: "organization", Label: "GitHub organization",
			Value: o.Login, URL: u, Snippet: helpers.Truncate(o.Description, 200),
			Confidence: models.ConfidenceHigh,
			Reasons:    []string{"GitHub API lists this public organization membership for @" + apiLogin},
			Attributes: models.EvidenceAttributes{
				Query: login, QueryOrigin: origin, Username: o.Login, ProfileURL: u, Verification: "api",
			},
		})
	}
	note := fmt.Sprintf("%d public organization(s) collected", len(evs))
	if len(evs) == 0 {
		note = "no public organizations"
	}
	return sectionResult{
		Source: "github:organizations", Stage: "organizations", Evidence: evs,
		Run: models.SourceRun{Source: "github:organizations", Status: "ok", Results: len(evs), Note: note},
	}
}

func (m *Module) eventSection(ctx context.Context, login, origin, apiLogin, profileURL string) sectionResult {
	events, err := m.gh.ListPublicEvents(ctx, apiLogin)
	if err != nil {
		return sectionResult{Source: "github:events", Stage: "events", Run: m.sourceFailure("events", err)}
	}
	if len(events) == 0 {
		return sectionResult{
			Source: "github:events", Stage: "events",
			Run: models.SourceRun{Source: "github:events", Status: "empty", Note: "no recent public events"},
		}
	}
	latest := events[0]
	for _, e := range events[1:] {
		if e.CreatedAt > latest.CreatedAt {
			latest = e
		}
	}
	snippet := fmt.Sprintf("Most recent public event: %s", latest.Type)
	if latest.Repo.Name != "" {
		snippet += " in " + latest.Repo.Name
	}
	if latest.CreatedAt != "" {
		snippet += " (" + latest.CreatedAt + ")"
	}
	ev := models.Evidence{
		Module: "github", Source: "github", Kind: "activity", Label: "GitHub public activity",
		Value: fmt.Sprintf("%d recent public event(s)", len(events)),
		URL:   profileURL + "?tab=overview", Snippet: snippet,
		Confidence: models.ConfidenceHigh,
		Reasons:    []string{"GitHub public events API returned recent activity for @" + apiLogin},
		Notes:      "Public events visible on the profile; absence of events does not imply inactivity.",
		Attributes: models.EvidenceAttributes{
			Query: login, QueryOrigin: origin, Username: apiLogin, ProfileURL: profileURL, Verification: "api",
		},
		Metadata: map[string]string{
			"event_count": fmt.Sprintf("%d", len(events)),
			"latest_type": latest.Type,
			"latest_at":   latest.CreatedAt,
		},
	}
	return sectionResult{
		Source: "github:events", Stage: "events", Evidence: []models.Evidence{ev},
		Run: models.SourceRun{Source: "github:events", Status: "ok", Results: 1, Note: fmt.Sprintf("%d recent public event(s)", len(events))},
	}
}
