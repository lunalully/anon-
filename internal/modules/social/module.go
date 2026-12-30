// Package social implements API-verified username lookups on platforms that
// expose public, documented lookup endpoints: Hacker News, GitLab and Keybase.
package social

import (
	"bytes"
	"context"
	"encoding/json"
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

// Module implements API-verified social profile lookups.
type Module struct {
	cfg    *config.Config
	client *collectors.Client

	// Endpoint overrides are used by tests; empty values select public APIs.
	hnBase      string
	gitlabBase  string
	keybaseBase string
}

var _ core.Collector = (*Module)(nil)

// New constructs the social module.
func New(cfg *config.Config, client *collectors.Client) (*Module, error) {
	if cfg == nil || client == nil {
		return nil, errors.New("social: config and HTTP client are required")
	}
	return &Module{cfg: cfg, client: client}, nil
}

// Info implements core.Collector.
func (m *Module) Info() models.ModuleInfo {
	return models.ModuleInfo{
		ID:          "social",
		Name:        "Social Intelligence",
		Description: "Looks up public profiles by exact username using structured APIs (Hacker News Firebase, GitLab REST and Keybase lookup).",
		Version:     "1.0.0",
		Sources:     []string{"Hacker News Firebase API", "GitLab public API v4", "Keybase public lookup API"},
		Capabilities: []string{
			"exact-username verification against API records",
			"public profile metadata and self-declared links",
			"no authentication, scraping or account enumeration",
		},
		RequiresAuth: false,
		Enabled:      m.cfg.Modules.Social.Enabled,
	}
}

type providerFunc func(ctx context.Context, username, origin string) ([]models.Evidence, models.SourceRun)

// Collect implements core.Collector.
func (m *Module) Collect(ctx context.Context, target models.Target, opts models.RunOptions) (*models.ModuleResult, error) {
	if target.Type != models.TargetUsername {
		return nil, fmt.Errorf("social module requires a username target (got %s)", target.Type)
	}
	username, err := normalizer.NormalizeUsername(target.Value)
	if err != nil {
		return nil, err
	}
	type provider struct {
		name string
		fn   providerFunc
	}
	filter := map[string]bool{}
	for _, s := range opts.Sites {
		if v := strings.ToLower(strings.TrimSpace(s)); v != "" {
			filter[v] = true
		}
	}
	allowed := func(name string) bool { return len(filter) == 0 || filter[name] }
	var providers []provider
	if m.cfg.Sources.Social.HackerNews && allowed("hackernews") {
		providers = append(providers, provider{"hackernews", m.lookupHackerNews})
	}
	if m.cfg.Sources.Social.GitLab && allowed("gitlab") {
		providers = append(providers, provider{"gitlab", m.lookupGitLab})
	}
	if m.cfg.Sources.Social.Keybase && allowed("keybase") {
		providers = append(providers, provider{"keybase", m.lookupKeybase})
	}
	res := &models.ModuleResult{}
	if len(providers) == 0 {
		res.Notes = append(res.Notes, "No social API sources selected or enabled in configuration.")
		return res, nil
	}

	limit := m.cfg.Modules.Social.MaxConcurrency
	if limit < 1 {
		limit = 1
	}
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	var mu sync.Mutex
	completed := 0
	found := 0
	for _, p := range providers {
		p := p
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			ev, sr := p.fn(ctx, username, target.Origin)
			mu.Lock()
			res.Sources = append(res.Sources, sr)
			res.Evidence = append(res.Evidence, ev...)
			completed++
			if len(ev) > 0 {
				found++
			}
			done, foundNow := completed, found
			mu.Unlock()
			core.EmitProgress(ctx, models.ProgressEvent{
				Type: "source", Source: p.name, Stage: "social", Status: sr.Status,
				Message: sr.Source, Completed: done, Total: len(providers), Results: foundNow, Sources: done,
			})
		}()
	}
	wg.Wait()
	// Deterministic ordering.
	sortSources(res.Sources)
	sortEvidence(res.Evidence)
	res.Notes = append(res.Notes, fmt.Sprintf("Checked %d social API sources for @%s: %d with a matching public profile.", len(res.Sources), username, found))
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	return res, nil
}

func sortSources(s []models.SourceRun) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j].Source < s[j-1].Source; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func sortEvidence(e []models.Evidence) {
	for i := 1; i < len(e); i++ {
		for j := i; j > 0 && strings.ToLower(e[j].Label) < strings.ToLower(e[j-1].Label); j-- {
			e[j], e[j-1] = e[j-1], e[j]
		}
	}
}

func failureSource(source string, err error) models.SourceRun {
	status := "error"
	note := helpers.Truncate(err.Error(), 180)
	code := collectors.StatusCode(err)
	switch {
	case collectors.IsNotFound(err):
		status = "not_found"
		note = "no public profile"
	case code == http.StatusTooManyRequests:
		status = "rate_limited"
		note = "upstream rate limit (HTTP 429)"
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		status = "blocked"
		note = fmt.Sprintf("upstream refused request (HTTP %d)", code)
	}
	return models.SourceRun{Source: source, Status: status, Note: note}
}

func (m *Module) getJSON(ctx context.Context, rawURL string, out any) error {
	resp, err := m.client.DoJSON(ctx, http.MethodGet, rawURL, nil, nil, out)
	if err != nil {
		return err
	}
	_ = resp
	return nil
}

func (m *Module) lookupHackerNews(ctx context.Context, username, origin string) ([]models.Evidence, models.SourceRun) {
	base := strings.TrimRight(m.hnBase, "/")
	if base == "" {
		base = "https://hacker-news.firebaseio.com/v0"
	}
	rawURL := base + "/user/" + url.PathEscape(username) + ".json"
	var user struct {
		ID      string `json:"id"`
		Created int64  `json:"created"`
		Karma   int    `json:"karma"`
		About   string `json:"about"`
	}
	var raw json.RawMessage
	if err := m.getJSON(ctx, rawURL, &raw); err != nil {
		return nil, failureSource("hackernews", err)
	}
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, models.SourceRun{Source: "hackernews", Status: "not_found", Note: "no public profile"}
	}
	if err := json.Unmarshal(raw, &user); err != nil {
		return nil, models.SourceRun{Source: "hackernews", Status: "error", Note: "unreadable API response"}
	}
	if !strings.EqualFold(user.ID, username) {
		return nil, models.SourceRun{Source: "hackernews", Status: "not_found", Note: "no exact username match"}
	}
	profileURL := "https://news.ycombinator.com/user?id=" + url.QueryEscape(user.ID)
	bio := helpers.Truncate(parser.StripHTML(user.About), 400)
	links := parser.ExtractURLs(user.About)
	meta := map[string]string{"karma": fmt.Sprintf("%d", user.Karma)}
	if user.Created > 0 {
		meta["created_at"] = time.Unix(user.Created, 0).UTC().Format(time.RFC3339)
	}
	ev := models.Evidence{
		Module: "social", Source: "hackernews", Kind: "profile", Label: "Hacker News",
		Value: user.ID, URL: profileURL, Snippet: bio, Confidence: models.ConfidenceHigh,
		Reasons: []string{"Hacker News Firebase API returned a public user record for the exact username"},
		Notes:   "API-verified account presence; account ownership is not established.",
		Attributes: models.EvidenceAttributes{
			Query: username, QueryOrigin: origin, Username: user.ID, DisplayName: user.ID,
			Bio: bio, Links: links, ProfileURL: profileURL, Verification: "api",
		},
		Metadata: meta,
	}
	if len(links) > 0 {
		ev.Attributes.Website = links[0]
	}
	return []models.Evidence{ev}, models.SourceRun{Source: "hackernews", Status: "ok", Results: 1, Note: "public profile found"}
}

func (m *Module) lookupGitLab(ctx context.Context, username, origin string) ([]models.Evidence, models.SourceRun) {
	base := strings.TrimRight(m.gitlabBase, "/")
	if base == "" {
		base = "https://gitlab.com/api/v4"
	}
	rawURL := base + "/users?username=" + url.QueryEscape(username)
	var users []struct {
		ID           int64  `json:"id"`
		Username     string `json:"username"`
		Name         string `json:"name"`
		State        string `json:"state"`
		WebURL       string `json:"web_url"`
		CreatedAt    string `json:"created_at"`
		Bio          string `json:"bio"`
		Location     string `json:"location"`
		PublicEmail  string `json:"public_email"`
		WebsiteURL   string `json:"website_url"`
		Organization string `json:"organization"`
	}
	if err := m.getJSON(ctx, rawURL, &users); err != nil {
		return nil, failureSource("gitlab", err)
	}
	for _, u := range users {
		if !strings.EqualFold(u.Username, username) {
			continue
		}
		profileURL := u.WebURL
		if profileURL == "" {
			profileURL = "https://gitlab.com/" + url.PathEscape(u.Username)
		}
		links := []string{}
		if abs, ok := helpers.AbsoluteHTTPURL(u.WebsiteURL); ok {
			links = append(links, abs)
		}
		website := ""
		if len(links) > 0 {
			website = links[0]
		}
		meta := map[string]string{"user_id": fmt.Sprintf("%d", u.ID)}
		if u.State != "" {
			meta["state"] = u.State
		}
		if u.CreatedAt != "" {
			meta["created_at"] = u.CreatedAt
		}
		if u.Organization != "" {
			meta["organization"] = u.Organization
		}
		ev := models.Evidence{
			Module: "social", Source: "gitlab", Kind: "profile", Label: "GitLab",
			Value: u.Username, URL: profileURL, Snippet: helpers.Truncate(u.Bio, 400),
			Confidence: models.ConfidenceHigh,
			Reasons:    []string{"GitLab public API v4 returned an exact username match"},
			Notes:      "API-verified account presence; account ownership is not established.",
			Attributes: models.EvidenceAttributes{
				Query: username, QueryOrigin: origin, Username: u.Username, DisplayName: u.Name,
				Bio: helpers.Truncate(u.Bio, 600), Website: website, Links: links,
				Location: u.Location, PublicEmail: strings.ToLower(strings.TrimSpace(u.PublicEmail)),
				ProfileURL: profileURL, Verification: "api",
			},
			Metadata: meta,
		}
		return []models.Evidence{ev}, models.SourceRun{Source: "gitlab", Status: "ok", Results: 1, Note: "public profile found"}
	}
	return nil, models.SourceRun{Source: "gitlab", Status: "not_found", Note: "no exact username match"}
}

func (m *Module) lookupKeybase(ctx context.Context, username, origin string) ([]models.Evidence, models.SourceRun) {
	base := strings.TrimRight(m.keybaseBase, "/")
	if base == "" {
		base = "https://keybase.io"
	}
	rawURL := base + "/_/api/1.0/user/lookup.json?usernames=" + url.QueryEscape(username)
	var payload struct {
		Status struct {
			Code int    `json:"code"`
			Name string `json:"name"`
		} `json:"status"`
		Them []struct {
			ID     string `json:"id"`
			Basics struct {
				Username      string `json:"username"`
				UsernameCased string `json:"username_cased"`
				Ctime         int64  `json:"ctime"`
			} `json:"basics"`
			Profile struct {
				FullName string `json:"full_name"`
				Location string `json:"location"`
				Bio      string `json:"bio"`
				Website  string `json:"website"`
			} `json:"profile"`
			ProofsSummary struct {
				ByPresentationGroup map[string][]struct {
					ProofType  string `json:"proof_type"`
					Nametag    string `json:"nametag"`
					State      int    `json:"state"`
					ServiceURL string `json:"service_url"`
					HumanURL   string `json:"human_url"`
				} `json:"by_presentation_group"`
			} `json:"proofs_summary"`
		} `json:"them"`
	}
	if err := m.getJSON(ctx, rawURL, &payload); err != nil {
		return nil, failureSource("keybase", err)
	}
	if payload.Status.Code != 0 {
		return nil, models.SourceRun{Source: "keybase", Status: "error", Note: "Keybase API error: " + helpers.Truncate(payload.Status.Name, 80)}
	}
	for _, u := range payload.Them {
		if !strings.EqualFold(u.Basics.Username, username) {
			continue
		}
		display := u.Basics.UsernameCased
		if display == "" {
			display = u.Basics.Username
		}
		profileURL := "https://keybase.io/" + url.PathEscape(display)
		var proofLinks []string
		proofCount := 0
		for _, proofs := range u.ProofsSummary.ByPresentationGroup {
			for _, p := range proofs {
				if p.State != 1 {
					continue
				}
				proofCount++
				if abs, ok := helpers.AbsoluteHTTPURL(p.ServiceURL); ok {
					proofLinks = append(proofLinks, abs)
				}
			}
		}
		// Map iteration order over proof groups is random; sort for
		// deterministic evidence/report output.
		sort.Strings(proofLinks)
		links := []string{}
		if abs, ok := helpers.AbsoluteHTTPURL(u.Profile.Website); ok {
			links = append(links, abs)
		}
		links = append(links, proofLinks...)
		links = helpers.UniqueStrings(links)
		website := ""
		if len(links) > 0 {
			website = links[0]
		}
		meta := map[string]string{"user_id": u.ID, "verified_proofs": fmt.Sprintf("%d", proofCount)}
		if u.Basics.Ctime > 0 {
			meta["created_at"] = time.Unix(u.Basics.Ctime, 0).UTC().Format(time.RFC3339)
		}
		ev := models.Evidence{
			Module: "social", Source: "keybase", Kind: "profile", Label: "Keybase",
			Value: display, URL: profileURL, Snippet: helpers.Truncate(u.Profile.Bio, 400),
			Confidence: models.ConfidenceHigh,
			Reasons:    []string{"Keybase public lookup API returned an exact username"},
			Notes:      "API-verified account presence. Verified Keybase proofs are included as self-declared public links.",
			Attributes: models.EvidenceAttributes{
				Query: username, QueryOrigin: origin, Username: display, DisplayName: u.Profile.FullName,
				Bio: helpers.Truncate(u.Profile.Bio, 600), Website: website, Links: links,
				Location: u.Profile.Location, ProfileURL: profileURL, Verification: "api",
			},
			Metadata: meta,
		}
		return []models.Evidence{ev}, models.SourceRun{Source: "keybase", Status: "ok", Results: 1, Note: fmt.Sprintf("public profile found (%d verified proof links)", proofCount)}
	}
	return nil, models.SourceRun{Source: "keybase", Status: "not_found", Note: "no exact username match"}
}
