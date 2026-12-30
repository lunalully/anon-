// Package web implements public web-mention collection through permitted
// search APIs: DuckDuckGo Instant Answer, Hacker News Algolia, Brave Search,
// Serper.dev and an operator-supplied SearXNG instance. ANON never scrapes
// search engine HTML pages or bypasses CAPTCHAs.
package web

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lunalully/anon-/internal/collectors"
	"github.com/lunalully/anon-/internal/config"
	"github.com/lunalully/anon-/internal/core"
	"github.com/lunalully/anon-/pkg/helpers"
	"github.com/lunalully/anon-/pkg/models"
)

// Module runs configured search providers for one selector.
type Module struct {
	cfg     *config.Config
	entries []providerEntry
}

type providerEntry struct {
	searcher collectors.Searcher
	label    string
	missing  string // non-empty when required configuration is missing
}

var _ core.Collector = (*Module)(nil)

// New constructs the web module from configuration.
func New(cfg *config.Config, client *collectors.Client) (*Module, error) {
	if cfg == nil || client == nil {
		return nil, errors.New("web: config and HTTP client are required")
	}
	var entries []providerEntry
	w := cfg.Sources.Web
	if w.DuckDuckGo {
		entries = append(entries, providerEntry{searcher: collectors.NewDuckDuckGoSearcher(client), label: "DuckDuckGo result"})
	}
	if w.HackerNews {
		entries = append(entries, providerEntry{searcher: collectors.NewHackerNewsSearcher(client), label: "Hacker News mention"})
	}
	if w.Brave {
		missing := ""
		if strings.TrimSpace(cfg.APIKeys.Brave) == "" {
			missing = "Brave Search enabled but api_keys.brave / BRAVE_API_KEY is not configured"
		}
		entries = append(entries, providerEntry{searcher: collectors.NewBraveSearcher(client, cfg.APIKeys.Brave), label: "Brave Search result", missing: missing})
	}
	if w.Serper {
		missing := ""
		if strings.TrimSpace(cfg.APIKeys.Serper) == "" {
			missing = "Serper enabled but api_keys.serper / SERPER_API_KEY is not configured"
		}
		entries = append(entries, providerEntry{searcher: collectors.NewSerperSearcher(client, cfg.APIKeys.Serper), label: "Serper search result", missing: missing})
	}
	if strings.TrimSpace(w.SearxngURL) != "" {
		entries = append(entries, providerEntry{searcher: collectors.NewSearxngSearcher(client, w.SearxngURL), label: "SearXNG result"})
	}
	return &Module{cfg: cfg, entries: entries}, nil
}

// NewWithProviders lets tests inject fake searchers.
func NewWithProviders(cfg *config.Config, entries []collectors.Searcher) *Module {
	m := &Module{cfg: cfg}
	for _, s := range entries {
		m.entries = append(m.entries, providerEntry{searcher: s, label: s.Name() + " result"})
	}
	return m
}

// Info implements core.Collector.
func (m *Module) Info() models.ModuleInfo {
	return models.ModuleInfo{
		ID:          "web",
		Name:        "Web & Digital Footprint",
		Description: "Collects public web mentions through permitted search APIs and the Hacker News Algolia index. No HTML scraping, CAPTCHA bypass or evasion.",
		Version:     "1.0.0",
		Sources: []string{
			"DuckDuckGo Instant Answer API",
			"Hacker News Algolia Search API",
			"Brave Search API (optional key; disabled by default)",
			"Serper.dev API (optional key; disabled by default)",
			"SearXNG instance (optional operator-supplied URL)",
		},
		Capabilities: []string{
			"quoted identifier and name lookup across configured providers",
			"provider-aware error reporting without leaking API keys",
			"cross-provider URL deduplication",
			"public mention evidence, never treated as identity confirmation",
		},
		RequiresAuth: false,
		Enabled:      m.cfg.Modules.Web.Enabled,
	}
}

func quotedQuery(value string) string {
	value = strings.ReplaceAll(strings.TrimSpace(value), `"`, "")
	value = strings.Join(strings.Fields(value), " ")
	return `"` + value + `"`
}

func (m *Module) Collect(ctx context.Context, target models.Target, opts models.RunOptions) (*models.ModuleResult, error) {
	value := strings.TrimSpace(target.Value)
	if value == "" {
		return nil, errors.New("web module: empty query")
	}
	query := quotedQuery(value)
	res := &models.ModuleResult{}
	if len(m.entries) == 0 {
		res.Notes = append(res.Notes, "No web search providers are enabled. Configure sources.web or a SearXNG URL.")
		return res, nil
	}
	limit := m.cfg.Sources.Web.MaxResults
	if limit <= 0 {
		limit = 10
	}
	type providerOutcome struct {
		results []collectors.SearchResult
		run     models.SourceRun
	}
	outcomes := make([]providerOutcome, len(m.entries))
	done := make(chan int, len(m.entries))
	var wg sync.WaitGroup
	for i, entry := range m.entries {
		i, entry := i, entry
		if entry.missing != "" {
			outcomes[i] = providerOutcome{run: models.SourceRun{Source: entry.searcher.Name(), Status: "skipped", Note: entry.missing}}
			done <- i
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			raw, err := entry.searcher.Search(ctx, query, limit)
			if err != nil {
				outcomes[i] = providerOutcome{run: classifyError(entry.searcher.Name(), err)}
			} else {
				outcomes[i] = providerOutcome{results: raw}
			}
			done <- i
		}()
	}
	allDone := make(chan struct{})
	go func() {
		finished := 0
		totalResults := 0
		for idx := range done {
			finished++
			totalResults += len(outcomes[idx].results)
			name := m.entries[idx].searcher.Name()
			status := outcomes[idx].run.Status
			if status == "" {
				status = "ok"
			}
			core.EmitProgress(ctx, models.ProgressEvent{
				Type: "source", Source: name, Stage: "web", Status: status,
				Completed: finished, Total: len(m.entries), Results: totalResults, Sources: finished,
			})
		}
		close(allDone)
	}()
	wg.Wait()
	close(done)
	<-allDone

	now := time.Now().UTC()
	seen := map[string]struct{}{}
	total := 0
	for i, entry := range m.entries {
		name := entry.searcher.Name()
		oc := outcomes[i]
		if oc.run.Status != "" {
			res.Sources = append(res.Sources, oc.run)
			continue
		}
		added := 0
		for _, r := range oc.results {
			if total >= 60 || added >= limit {
				break
			}
			key := canonicalURLKey(r.URL)
			if key == "" {
				continue
			}
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			abs, ok := helpers.AbsoluteHTTPURL(r.URL)
			if !ok {
				continue
			}
			title := strings.TrimSpace(r.Title)
			if title == "" {
				title = abs
			}
			meta := map[string]string{"provider": name, "query": query}
			for k, v := range r.Metadata {
				if v != "" {
					meta[k] = v
				}
			}
			if !r.PublishedAt.IsZero() {
				meta["published_at"] = r.PublishedAt.UTC().Format(time.RFC3339)
			}
			reason := fmt.Sprintf("%s returned this result for the quoted query %s", providerDisplay(name), query)
			ev := models.Evidence{
				Module: "web", Source: name, Kind: "mention", Label: entry.label,
				Value: helpers.Truncate(title, 160), URL: abs,
				CollectedAt: now, Snippet: helpers.Truncate(r.Snippet, 400),
				Confidence: models.ConfidenceLow, Reasons: []string{reason},
				Notes: "Search-engine result or public mention, not identity confirmation. Review the original source before drawing conclusions.",
				Attributes: models.EvidenceAttributes{
					Query: value, QueryOrigin: target.Origin, Domain: helpers.HostFromURL(abs),
					Website: abs, DisplayName: helpers.Truncate(title, 160), Verification: "search",
				},
				Metadata: meta,
			}
			res.Evidence = append(res.Evidence, ev)
			added++
			total++
		}
		run := models.SourceRun{Source: name, Status: "ok", Results: added}
		if added == 0 {
			run.Status = "empty"
			run.Note = "no results returned"
		} else {
			run.Note = fmt.Sprintf("%d unique result(s)", added)
		}
		res.Sources = append(res.Sources, run)
	}
	sort.SliceStable(res.Sources, func(i, j int) bool { return res.Sources[i].Source < res.Sources[j].Source })
	res.Notes = append(res.Notes, fmt.Sprintf("Queried %d web provider(s) for %s: %d unique public result(s).", len(m.entries), query, len(res.Evidence)))
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	return res, nil
}

func canonicalURLKey(raw string) string {
	abs, ok := helpers.AbsoluteHTTPURL(raw)
	if !ok {
		return ""
	}
	u, err := url.Parse(abs)
	if err != nil {
		return ""
	}
	u.Fragment = ""
	u.Host = strings.ToLower(u.Host)
	u.Path = strings.TrimRight(u.Path, "/")
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String()
}

func providerDisplay(name string) string {
	switch name {
	case "duckduckgo":
		return "DuckDuckGo Instant Answer API"
	case "hackernews":
		return "Hacker News Algolia API"
	case "brave":
		return "Brave Search API"
	case "serper":
		return "Serper API"
	case "searxng":
		return "SearXNG"
	default:
		return name
	}
}

func classifyError(provider string, err error) models.SourceRun {
	msg := err.Error()
	status := "error"
	switch {
	case strings.Contains(msg, "rate limit"):
		status = "rate_limited"
	case strings.Contains(msg, "authentication") || strings.Contains(msg, "authorization"):
		status = "error"
	case strings.Contains(msg, "quota") || strings.Contains(msg, "plan"):
		status = "error"
	}
	return models.SourceRun{Source: provider, Status: status, Note: helpers.Truncate(msg, 200)}
}
