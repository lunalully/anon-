package username

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/lunalully/anon-/data"
	"github.com/lunalully/anon-/internal/collectors"
	"github.com/lunalully/anon-/internal/config"
	"github.com/lunalully/anon-/internal/core"
	"github.com/lunalully/anon-/internal/normalizer"
	"github.com/lunalully/anon-/pkg/models"
)

// Module evaluates a bounded set of public profile rules for a username.
type Module struct {
	cfg     *config.Config
	client  *collectors.Client
	dataset *Dataset
}

var _ core.Collector = (*Module)(nil)

// New constructs the username module and loads its manifest.
func New(cfg *config.Config, client *collectors.Client) (*Module, error) {
	if cfg == nil {
		return nil, errors.New("username: nil config")
	}
	if client == nil {
		return nil, errors.New("username: nil HTTP client")
	}
	ds, err := LoadDataset(cfg.Sources.Username.DatasetPath)
	if err != nil {
		return nil, err
	}
	return &Module{cfg: cfg, client: client, dataset: ds}, nil
}

// Info implements core.Collector.
func (m *Module) Info() models.ModuleInfo {
	return models.ModuleInfo{
		ID:          "username",
		Name:        "Username Intelligence",
		Description: "Probes public profile rules for a username across a curated set (fast mode) or every compatible, non-NSFW site in the embedded manifest (deep mode).",
		Version:     "1.0.0",
		Sources: []string{
			"public profile pages (per-site rules)",
			"Sherlock-format site manifest snapshot " + shortCommit(),
		},
		Capabilities: []string{
			"status-code, missing-content and redirect rule evaluation",
			"WAF/challenge detection to reject false positives",
			"per-host rate limiting and bounded concurrency",
			"operator site filter and explicit alias support",
		},
		RequiresAuth: false,
		Enabled:      m.cfg.Modules.Username.Enabled,
	}
}

// controlUsername generates a random, pattern-compatible username that is
// extremely unlikely to exist. It is used for negative-control validation of
// rule-based findings so soft-404/login pages do not become false positives.
func controlUsername(site Site) string {
	for attempt := 0; attempt < 8; attempt++ {
		var b [6]byte
		if _, err := rand.Read(b[:]); err != nil {
			return ""
		}
		candidates := []string{
			"ctl" + hex.EncodeToString(b[:5]),  // 13 chars
			"zq" + hex.EncodeToString(b[:5]),   // 12 chars
			"anon" + hex.EncodeToString(b[:4]), // 12 chars
			"a" + hex.EncodeToString(b[:6]),    // 13 chars
		}
		for _, cand := range candidates {
			u, err := normalizer.NormalizeUsername(cand)
			if err != nil {
				continue
			}
			if site.regex == nil || site.regex.MatchString(u) {
				return u
			}
		}
	}
	return ""
}

// validateWithControl runs the same site rule with a random nonexistent
// handle. A site rule that "finds" the control is unreliable under the current
// response and the target finding is discarded. A rule that rejects the
// control is corroborated. If the control cannot be completed (blocked,
// rate-limited, error) the finding is downgraded to LOW confidence rather than
// silently trusted.
func (m *Module) validateWithControl(ctx context.Context, username, origin string, site Site, out probeOutcome) probeOutcome {
	if out.Evidence == nil || out.Status != "found" || out.Evidence.Attributes.Verification == "api" {
		return out
	}
	if ctx.Err() != nil {
		return out
	}
	control := controlUsername(site)
	if control == "" {
		out.Source.Note += "; negative control skipped (no pattern-compatible control handle)"
		return out
	}
	ctrl := m.probeSite(ctx, control, origin, site)
	source := slugify(site.Name)
	switch ctrl.Status {
	case "found":
		res := newOutcome("uncertain", source, "negative-control probe with a random nonexistent handle also matched; finding discarded as a likely false positive")
		return res
	case "not_found":
		out.Evidence.Reasons = append(out.Evidence.Reasons, "Negative-control probe with a randomly generated nonexistent handle did not match the site rule")
		out.Evidence.Metadata["negative_control"] = "passed"
		out.Source.Note += "; negative control passed"
		return out
	case "cancelled":
		return newOutcome("cancelled", source, "cancelled")
	default:
		out.Evidence.Confidence = models.ConfidenceLow
		out.Evidence.Reasons = append(out.Evidence.Reasons, fmt.Sprintf("Negative-control validation could not be completed (%s); finding downgraded to LOW confidence", ctrl.Status))
		out.Evidence.Metadata["negative_control"] = ctrl.Status
		out.Source.Note += "; negative-control check " + ctrl.Status + " (downgraded)"
		return out
	}
}

// KnowsSite reports whether the loaded manifest contains a site with this
// display name or slug. The planner uses it to validate --site filters.
func (m *Module) KnowsSite(name string) bool {
	_, ok := m.dataset.Lookup(name)
	return ok
}

func shortCommit() string {
	return data.SherlockCommit[:12]
}

// Collect implements core.Collector.
func (m *Module) Collect(ctx context.Context, target models.Target, opts models.RunOptions) (*models.ModuleResult, error) {
	if target.Type != models.TargetUsername {
		return nil, fmt.Errorf("username module requires a username target (got %s)", target.Type)
	}
	username, err := normalizer.NormalizeUsername(target.Value)
	if err != nil {
		return nil, err
	}
	sel := m.dataset.SelectSites(opts.Sites, opts.Deep, m.cfg.Sources.Username.IncludeNSFW, m.cfg.Sources.Username.MaxSites)
	if len(opts.Sites) > 0 {
		var problems []string
		if len(sel.Missing) > 0 {
			problems = append(problems, "unknown site(s): "+strings.Join(sel.Missing, ", "))
		}
		if len(sel.NSFW) > 0 {
			problems = append(problems, "NSFW site(s) require sources.username.include_nsfw=true: "+strings.Join(sel.NSFW, ", "))
		}
		if len(problems) > 0 {
			return nil, errors.New(strings.Join(problems, "; "))
		}
	}
	res := &models.ModuleResult{}
	if len(sel.Sites) == 0 {
		res.Notes = append(res.Notes, "No username sites selected.")
		return res, nil
	}

	concurrency := m.cfg.Modules.Username.MaxConcurrency
	if concurrency < 1 {
		concurrency = 1
	}
	if concurrency > len(sel.Sites) {
		concurrency = len(sel.Sites)
	}

	jobs := make(chan Site)
	var mu sync.Mutex
	var wg sync.WaitGroup
	var completed, found, executed atomic.Int64
	total := len(sel.Sites)

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for site := range jobs {
				if ctx.Err() != nil {
					return
				}
				out := m.probeSite(ctx, username, target.Origin, site)
				if out.Status == "found" && out.Evidence != nil {
					out = m.validateWithControl(ctx, username, target.Origin, site, out)
				}
				done := int(completed.Add(1))
				checked := int(executed.Load())
				if out.Status != "skipped" {
					checked = int(executed.Add(1))
				}
				if out.Status == "found" {
					found.Add(1)
				}
				mu.Lock()
				if out.Source.Source != "" {
					res.Sources = append(res.Sources, out.Source)
				}
				if out.Evidence != nil {
					ev := *out.Evidence
					res.Evidence = append(res.Evidence, ev)
				}
				mu.Unlock()
				core.EmitProgress(ctx, models.ProgressEvent{
					Type:      "source",
					Source:    site.Name,
					Stage:     "site",
					Status:    out.Status,
					Completed: done,
					Total:     total,
					Results:   int(found.Load()),
					Sources:   checked,
				})
			}
		}()
	}
	for _, site := range sel.Sites {
		select {
		case jobs <- site:
		case <-ctx.Done():
			break
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(jobs)
	wg.Wait()

	sort.Slice(res.Evidence, func(i, j int) bool {
		if res.Evidence[i].Label != res.Evidence[j].Label {
			return strings.ToLower(res.Evidence[i].Label) < strings.ToLower(res.Evidence[j].Label)
		}
		return res.Evidence[i].URL < res.Evidence[j].URL
	})
	sort.Slice(res.Sources, func(i, j int) bool { return res.Sources[i].Source < res.Sources[j].Source })

	foundN, errN, blockedN, notFoundN, skippedN := 0, 0, 0, 0, 0
	for _, s := range res.Sources {
		switch s.Status {
		case "ok":
			foundN++
		case "not_found":
			notFoundN++
		case "skipped":
			skippedN++
		case "blocked", "rate_limited", "uncertain":
			blockedN++
		default:
			errN++
		}
	}
	res.Notes = append(res.Notes, fmt.Sprintf(
		"Evaluated %d sites for @%s: %d passed (including negative-control checks), %d not found, %d blocked/uncertain, %d errors, %d skipped.",
		total, username, foundN, notFoundN, blockedN, errN, skippedN,
	))
	for _, s := range res.Sources {
		if s.Source != "linkedin" {
			continue
		}
		switch s.Status {
		case "blocked", "uncertain", "rate_limited", "error":
			res.Notes = append(res.Notes, fmt.Sprintf(
				"LinkedIn: direct profile probe refused (%s); ANON never bypasses LinkedIn authwall/reCAPTCHA. To surface LinkedIn profiles via public web search, configure Brave, Serper or SearXNG (ANON runs site:linkedin.com/in queries).",
				s.Note,
			))
		}
	}
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	return res, nil
}
