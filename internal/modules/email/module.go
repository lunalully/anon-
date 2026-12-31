// Package email implements non-invasive email intelligence from public
// sources: DNS mail policy records, Gravatar public profiles, documented
// breach exposure via Have I Been Pwned (optional key) and public GitHub
// commit metadata. It never authenticates, enumerates accounts, or accesses
// credentials.
package email

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lunalully/anon-/internal/collectors"
	"github.com/lunalully/anon-/internal/config"
	"github.com/lunalully/anon-/internal/core"
	"github.com/lunalully/anon-/internal/fingerprint"
	"github.com/lunalully/anon-/internal/normalizer"
	"github.com/lunalully/anon-/pkg/helpers"
	"github.com/lunalully/anon-/pkg/models"
)

// Resolver is the subset of net.Resolver used for DNS checks. It is an
// interface so tests can supply deterministic records.
type Resolver interface {
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// Module implements email intelligence.
type Module struct {
	cfg      *config.Config
	client   *collectors.Client
	gh       *collectors.GitHubClient
	resolver Resolver

	// Endpoint overrides for tests. Empty means the public service.
	gravatarBase string
	hibpBase     string
}

var _ core.Collector = (*Module)(nil)

// New constructs the email module with the system resolver.
func New(cfg *config.Config, client *collectors.Client) (*Module, error) {
	if cfg == nil || client == nil {
		return nil, errors.New("email: config and HTTP client are required")
	}
	return &Module{
		cfg: cfg, client: client,
		gh:       collectors.NewGitHubClient(client, cfg.APIKeys.GitHub, ""),
		resolver: net.DefaultResolver,
	}, nil
}

// NewWithDeps allows tests to inject resolver and GitHub client.
func NewWithDeps(cfg *config.Config, client *collectors.Client, resolver Resolver, gh *collectors.GitHubClient) *Module {
	return &Module{cfg: cfg, client: client, resolver: resolver, gh: gh}
}

// Info implements core.Collector.
func (m *Module) Info() models.ModuleInfo {
	return models.ModuleInfo{
		ID:          "email",
		Name:        "Email Intelligence",
		Description: "Checks public references associated with an email address: DNS mail policy, Gravatar public profile, documented breach exposure (HIBP, optional key) and public GitHub commit metadata.",
		Version:     "1.0.0",
		Sources: []string{
			"DNS MX/SPF/DMARC records",
			"Gravatar public profile endpoint (MD5 hash lookup)",
			"Have I Been Pwned breached-account API (optional API key)",
			"GitHub public commit search by author email",
		},
		Capabilities: []string{
			"domain mail-routing and anti-spoofing posture",
			"public Gravatar profile discovery",
			"documented breach-name exposure without credential access",
			"public commit attribution leads",
		},
		RequiresAuth: false,
		Enabled:      m.cfg.Modules.Email.Enabled,
	}
}

type providerResult struct {
	evidence []models.Evidence
	sources  []models.SourceRun
}

// Collect implements core.Collector.
func (m *Module) Collect(ctx context.Context, target models.Target, opts models.RunOptions) (*models.ModuleResult, error) {
	if target.Type != models.TargetEmail {
		return nil, fmt.Errorf("email module requires an email target (got %s)", target.Type)
	}
	parts, err := normalizer.NormalizeEmail(target.Value)
	if err != nil {
		return nil, err
	}
	res := &models.ModuleResult{}
	type provider struct {
		name string
		fn   func(context.Context, string, normalizer.EmailParts, string) providerResult
	}
	providers := []provider{
		{"dns", m.lookupDNS},
		{"gravatar", m.lookupGravatar},
		{"hibp", m.lookupHIBP},
		{"github", m.lookupGitHubCommits},
	}
	limit := m.cfg.Modules.Email.MaxConcurrency
	if limit < 1 {
		limit = 1
	}
	sem := make(chan struct{}, limit)
	results := make([]providerResult, len(providers))
	done := make(chan int, len(providers))
	var wg sync.WaitGroup
	for i, p := range providers {
		i, p := i, p
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			results[i] = p.fn(ctx, parts.Normalized, parts, target.Origin)
			done <- i
		}()
	}
	// Drain completion events while providers run, emitting progress.
	allDone := make(chan struct{})
	go func() {
		finished := 0
		for idx := range done {
			finished++
			srcCount := 0
			resCount := 0
			for _, s := range results[idx].sources {
				srcCount++
				resCount += s.Results
			}
			stage := providers[idx].name
			status := "ok"
			if len(results[idx].sources) > 0 {
				status = results[idx].sources[0].Status
			}
			core.EmitProgress(ctx, models.ProgressEvent{
				Type: "source", Source: stage, Stage: stage, Status: status,
				Completed: finished, Total: len(providers), Results: resCount, Sources: srcCount,
			})
		}
		close(allDone)
	}()
	wg.Wait()
	close(done)
	<-allDone

	for _, r := range results {
		res.Evidence = append(res.Evidence, r.evidence...)
		res.Sources = append(res.Sources, r.sources...)
	}
	sort.SliceStable(res.Evidence, func(i, j int) bool {
		if res.Evidence[i].Source != res.Evidence[j].Source {
			return res.Evidence[i].Source < res.Evidence[j].Source
		}
		if res.Evidence[i].Kind != res.Evidence[j].Kind {
			return res.Evidence[i].Kind < res.Evidence[j].Kind
		}
		return res.Evidence[i].Value < res.Evidence[j].Value
	})
	class := fingerprint.EmailDomainClass(parts.Domain)
	res.Notes = append(res.Notes,
		fmt.Sprintf("Email domain %s classified as %s (coarse heuristic, not a reputation verdict).", parts.Domain, class),
		"Method: public DNS/API lookups only. No authentication, password-recovery probing, account enumeration or credential access is performed.",
	)
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	return res, nil
}

func (m *Module) lookupDNS(ctx context.Context, email string, parts normalizer.EmailParts, origin string) providerResult {
	var out providerResult
	now := time.Now().UTC()
	attr := models.EvidenceAttributes{Query: email, QueryOrigin: origin, Domain: parts.Domain, Verification: "dns"}

	// MX
	if mxs, err := m.resolver.LookupMX(ctx, parts.Domain); err != nil {
		out.sources = append(out.sources, dnsFailureSource("dns:mx", err))
	} else if len(mxs) == 0 {
		out.sources = append(out.sources, models.SourceRun{Source: "dns:mx", Status: "empty", Note: "no MX records published"})
	} else {
		sorted := append([]*net.MX(nil), mxs...)
		sort.SliceStable(sorted, func(i, j int) bool {
			if sorted[i].Pref != sorted[j].Pref {
				return sorted[i].Pref < sorted[j].Pref
			}
			return sorted[i].Host < sorted[j].Host
		})
		records := make([]string, 0, len(sorted))
		hosts := make([]string, 0, len(sorted))
		for _, mx := range sorted {
			host := strings.TrimSuffix(mx.Host, ".")
			records = append(records, fmt.Sprintf("%d %s", mx.Pref, host))
			hosts = append(hosts, host)
		}
		attrCopy := attr
		out.evidence = append(out.evidence, models.Evidence{
			Module: "email", Source: "dns", Kind: "dns", Label: "MX records",
			Value: strings.Join(records, ", "), URL: "", CollectedAt: now,
			Confidence: models.ConfidenceHigh,
			Reasons:    []string{"Public DNS MX lookup for " + parts.Domain},
			Notes:      "Mail exchanger records describe where the domain accepts email; they do not identify the mailbox owner.",
			Attributes: attrCopy,
			Metadata:   map[string]string{"domain": parts.Domain, "mx_hosts": strings.Join(hosts, ", ")},
		})
		out.sources = append(out.sources, models.SourceRun{Source: "dns:mx", Status: "ok", Results: 1, Note: fmt.Sprintf("%d MX record(s)", len(records))})
	}

	// SPF
	if spf, found, err := m.findTXT(ctx, parts.Domain, func(s string) bool {
		return strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), "v=spf1")
	}); err != nil {
		out.sources = append(out.sources, dnsFailureSource("dns:spf", err))
	} else if !found {
		out.sources = append(out.sources, models.SourceRun{Source: "dns:spf", Status: "empty", Note: "no SPF record found"})
	} else {
		attrCopy := attr
		out.evidence = append(out.evidence, models.Evidence{
			Module: "email", Source: "dns", Kind: "dns", Label: "SPF record",
			Value: helpers.Truncate(spf, 300), CollectedAt: now, Confidence: models.ConfidenceHigh,
			Reasons:    []string{"Public DNS TXT lookup returned an SPF policy for " + parts.Domain},
			Notes:      "Sender Policy Framework record; indicates which hosts the domain authorizes to send mail.",
			Attributes: attrCopy, Metadata: map[string]string{"domain": parts.Domain},
		})
		out.sources = append(out.sources, models.SourceRun{Source: "dns:spf", Status: "ok", Results: 1, Note: "SPF record found"})
	}

	// DMARC
	if dmarc, found, err := m.findTXT(ctx, "_dmarc."+parts.Domain, func(s string) bool {
		return strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), "v=dmarc1")
	}); err != nil {
		out.sources = append(out.sources, dnsFailureSource("dns:dmarc", err))
	} else if !found {
		out.sources = append(out.sources, models.SourceRun{Source: "dns:dmarc", Status: "empty", Note: "no DMARC record found"})
	} else {
		attrCopy := attr
		meta := map[string]string{"domain": parts.Domain}
		if p := dmarcPolicy(dmarc); p != "" {
			meta["policy"] = p
		}
		out.evidence = append(out.evidence, models.Evidence{
			Module: "email", Source: "dns", Kind: "dns", Label: "DMARC record",
			Value: helpers.Truncate(dmarc, 300), CollectedAt: now, Confidence: models.ConfidenceHigh,
			Reasons:    []string{"Public DNS TXT lookup returned a DMARC policy for " + parts.Domain},
			Notes:      "Domain-based Message Authentication policy; relevant to domain hygiene, not mailbox ownership.",
			Attributes: attrCopy, Metadata: meta,
		})
		out.sources = append(out.sources, models.SourceRun{Source: "dns:dmarc", Status: "ok", Results: 1, Note: "DMARC record found"})
	}
	return out
}

func (m *Module) findTXT(ctx context.Context, name string, match func(string) bool) (string, bool, error) {
	records, err := m.resolver.LookupTXT(ctx, name)
	if err != nil {
		return "", false, err
	}
	for _, r := range records {
		if match(r) {
			return strings.TrimSpace(r), true, nil
		}
	}
	return "", false, nil
}

func dnsFailureSource(source string, err error) models.SourceRun {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
		return models.SourceRun{Source: source, Status: "empty", Note: "DNS record not found"}
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return models.SourceRun{Source: source, Status: "error", Note: helpers.Truncate(err.Error(), 120)}
	}
	return models.SourceRun{Source: source, Status: "error", Note: "DNS lookup failed: " + helpers.Truncate(err.Error(), 120)}
}

func dmarcPolicy(record string) string {
	for _, part := range strings.Split(record, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(strings.ToLower(part), "p=") {
			return strings.TrimSpace(part[2:])
		}
	}
	return ""
}

func (m *Module) lookupGravatar(ctx context.Context, email string, parts normalizer.EmailParts, origin string) providerResult {
	if !m.cfg.Sources.Email.Gravatar {
		return providerResult{sources: []models.SourceRun{{Source: "gravatar", Status: "skipped", Note: "disabled in configuration"}}}
	}
	base := strings.TrimRight(m.gravatarBase, "/")
	if base == "" {
		base = "https://secure.gravatar.com"
	}
	// Gravatar's public profile endpoint is keyed by the MD5 hash of the
	// lower-case email address. MD5 is mandated by the service and is not used
	// here for security.
	sum := md5.Sum([]byte(strings.ToLower(strings.TrimSpace(email))))
	hash := hex.EncodeToString(sum[:])
	resp, err := m.client.Do(ctx, base+"/"+hash+".json", collectors.RequestOptions{Method: http.MethodGet, Cache: true})
	if err != nil {
		return providerResult{sources: []models.SourceRun{providerErrorSource("gravatar", err)}}
	}
	if resp.Status == http.StatusNotFound {
		return providerResult{sources: []models.SourceRun{{Source: "gravatar", Status: "not_found", Note: "no public Gravatar profile for this email hash"}}}
	}
	if resp.Status < 200 || resp.Status >= 300 {
		return providerResult{sources: []models.SourceRun{providerErrorSource("gravatar", &collectors.HTTPStatusError{StatusCode: resp.Status, Method: http.MethodGet, Host: "secure.gravatar.com"})}}
	}
	var payload struct {
		Entry []struct {
			ProfileURL        string `json:"profile_url"`
			PreferredUsername string `json:"preferredUsername"`
			DisplayName       string `json:"displayName"`
			AboutMe           string `json:"aboutMe"`
			CurrentLocation   string `json:"currentLocation"`
			Urls              []struct {
				Title string `json:"title"`
				Value string `json:"value"`
			} `json:"urls"`
		} `json:"entry"`
	}
	if err := json.Unmarshal(resp.Body, &payload); err != nil {
		return providerResult{sources: []models.SourceRun{{Source: "gravatar", Status: "error", Note: "unreadable Gravatar response"}}}
	}
	if len(payload.Entry) == 0 {
		return providerResult{sources: []models.SourceRun{{Source: "gravatar", Status: "not_found", Note: "empty Gravatar response"}}}
	}
	e := payload.Entry[0]
	profileURL := e.ProfileURL
	if _, ok := helpers.AbsoluteHTTPURL(profileURL); !ok {
		profileURL = "https://gravatar.com/" + url.PathEscape(hash)
	}
	links := []string{}
	for _, u := range e.Urls {
		if abs, ok := helpers.AbsoluteHTTPURL(u.Value); ok {
			links = append(links, abs)
		}
	}
	links = helpers.UniqueStrings(links)
	website := ""
	if len(links) > 0 {
		website = links[0]
	}
	value := strings.TrimSpace(e.PreferredUsername)
	if value == "" {
		value = strings.TrimSpace(e.DisplayName)
	}
	if value == "" {
		value = "gravatar:" + hash[:8]
	}
	bio := helpers.Truncate(e.AboutMe, 500)
	ev := models.Evidence{
		Module: "email", Source: "gravatar", Kind: "profile", Label: "Gravatar",
		Value: value, URL: profileURL, Snippet: helpers.Truncate(bio, 400),
		Confidence: models.ConfidenceHigh,
		Reasons:    []string{"Gravatar public profile endpoint resolved the MD5 hash of the normalized email address"},
		Notes:      "Account existence is verified by Gravatar's public hash lookup. Ownership of the email address is not independently proven.",
		Attributes: models.EvidenceAttributes{
			Query: email, QueryOrigin: origin, Username: e.PreferredUsername,
			DisplayName: strings.TrimSpace(e.DisplayName), Bio: bio, Website: website,
			Links: links, Location: strings.TrimSpace(e.CurrentLocation),
			ProfileURL: profileURL, Verification: "api",
		},
		Metadata: map[string]string{"gravatar_hash": hash},
	}
	return providerResult{
		evidence: []models.Evidence{ev},
		sources:  []models.SourceRun{{Source: "gravatar", Status: "ok", Results: 1, Note: "public Gravatar profile found"}},
	}
}

func (m *Module) lookupHIBP(ctx context.Context, email string, parts normalizer.EmailParts, origin string) providerResult {
	if !m.cfg.Sources.Email.HIBP {
		return providerResult{sources: []models.SourceRun{{Source: "hibp", Status: "skipped", Note: "disabled in configuration"}}}
	}
	if strings.TrimSpace(m.cfg.APIKeys.HIBP) == "" {
		return providerResult{sources: []models.SourceRun{{Source: "hibp", Status: "skipped", Note: "no API key configured (api_keys.hibp or HIBP_API_KEY)"}}}
	}
	base := strings.TrimRight(m.hibpBase, "/")
	if base == "" {
		base = "https://haveibeenpwned.com/api/v3"
	}
	u := base + "/breachedaccount/" + url.PathEscape(email) + "?truncateResponse=true"
	headers := map[string]string{"hibp-api-key": m.cfg.APIKeys.HIBP, "Accept": "application/json", "User-Agent": m.client.UserAgent}
	resp, err := m.client.Do(ctx, u, collectors.RequestOptions{Method: http.MethodGet, Headers: headers, Cache: true})
	if err != nil {
		return providerResult{sources: []models.SourceRun{providerErrorSource("hibp", err)}}
	}
	switch {
	case resp.Status == http.StatusNotFound:
		return providerResult{sources: []models.SourceRun{{Source: "hibp", Status: "not_found", Note: "no documented breach found for this address"}}}
	case resp.Status == http.StatusUnauthorized:
		return providerResult{sources: []models.SourceRun{{Source: "hibp", Status: "error", Note: "HIBP rejected the API key (HTTP 401)"}}}
	case resp.Status == http.StatusTooManyRequests:
		return providerResult{sources: []models.SourceRun{{Source: "hibp", Status: "rate_limited", Note: "HIBP rate limit reached (HTTP 429)"}}}
	case resp.Status < 200 || resp.Status >= 300:
		return providerResult{sources: []models.SourceRun{{Source: "hibp", Status: "error", Note: fmt.Sprintf("HIBP returned HTTP %d", resp.Status)}}}
	}
	var breaches []string
	if err := json.Unmarshal(resp.Body, &breaches); err != nil {
		return providerResult{sources: []models.SourceRun{{Source: "hibp", Status: "error", Note: "unreadable HIBP response"}}}
	}
	if len(breaches) == 0 {
		return providerResult{sources: []models.SourceRun{{Source: "hibp", Status: "empty", Note: "no documented breach found for this address"}}}
	}
	now := time.Now().UTC()
	evs := make([]models.Evidence, 0, len(breaches))
	for _, name := range breaches {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		anchor := strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
		evs = append(evs, models.Evidence{
			Module: "email", Source: "hibp", Kind: "breach", Label: "Have I Been Pwned breach",
			Value: name, URL: "https://haveibeenpwned.com/PwnedWebsites#" + anchor,
			CollectedAt: now, Confidence: models.ConfidenceHigh,
			Reasons: []string{"HIBP breached-account API listed this breach name for the submitted email address"},
			Notes:   "Breach name only. ANON did not request, receive or store passwords, password hashes or credentials.",
			Attributes: models.EvidenceAttributes{
				Query: email, QueryOrigin: origin, Domain: parts.Domain, Verification: "api",
			},
			Metadata: map[string]string{"breach": name, "truncated_response": "true"},
		})
	}
	return providerResult{
		evidence: evs,
		sources:  []models.SourceRun{{Source: "hibp", Status: "ok", Results: len(evs), Note: fmt.Sprintf("%d documented breach name(s) returned", len(evs))}},
	}
}

func (m *Module) lookupGitHubCommits(ctx context.Context, email string, parts normalizer.EmailParts, origin string) providerResult {
	if !m.cfg.Sources.Email.GitHubCommits {
		return providerResult{sources: []models.SourceRun{{Source: "github:commits", Status: "skipped", Note: "disabled in configuration"}}}
	}
	want := m.cfg.Sources.Email.MaxCommits
	if want <= 0 {
		want = 10
	}
	// Over-fetch candidates so private/internal commits (visible only because
	// an operator token has access to them) can be discarded without starving
	// the public result limit.
	fetch := want * 4
	if fetch < 25 {
		fetch = 25
	}
	if fetch > 100 {
		fetch = 100
	}
	items, total, err := m.gh.SearchCommitsByEmail(ctx, email, fetch)
	if err != nil {
		if errors.Is(err, collectors.ErrGitHubNotFound) {
			return providerResult{sources: []models.SourceRun{{Source: "github:commits", Status: "not_found", Note: "no public commits matched this author email"}}}
		}
		var rl *collectors.GitHubRateLimitError
		if errors.As(err, &rl) {
			return providerResult{sources: []models.SourceRun{{Source: "github:commits", Status: "rate_limited", Note: rl.Error()}}}
		}
		return providerResult{sources: []models.SourceRun{providerErrorSource("github:commits", err)}}
	}
	if len(items) == 0 {
		return providerResult{sources: []models.SourceRun{{Source: "github:commits", Status: "not_found", Note: "no public commits matched this author email"}}}
	}
	now := time.Now().UTC()
	evs := make([]models.Evidence, 0, min(want, len(items)))
	ignoredNonPublic := 0
	for _, it := range items {
		// GitHub's commit search can include private/internal repositories when
		// the request is authenticated. ANON is public-source only: never turn
		// token-visible private commits into evidence, even when a token is set.
		if !commitRepositoryIsPublic(it) {
			ignoredNonPublic++
			continue
		}
		if len(evs) >= want {
			break
		}
		sha := it.SHA
		shortSHA := sha
		if len(shortSHA) > 7 {
			shortSHA = shortSHA[:7]
		}
		value := it.Repository.FullName
		if value == "" {
			value = "commit"
		}
		if shortSHA != "" {
			value += "@" + shortSHA
		}
		login := ""
		profileURL := ""
		if it.Author != nil {
			login = it.Author.Login
			profileURL = it.Author.HTMLURL
		}
		if profileURL == "" && login != "" {
			profileURL = "https://github.com/" + url.PathEscape(login)
		}
		msg := strings.TrimSpace(it.Commit.Message)
		if i := strings.IndexByte(msg, '\n'); i >= 0 {
			msg = msg[:i]
		}
		snippet := msg
		if it.Commit.Author.Name != "" {
			snippet = strings.TrimSpace(it.Commit.Author.Name + " — " + msg)
		}
		meta := map[string]string{
			"sha":        sha,
			"repository": it.Repository.FullName,
		}
		if it.Commit.Author.Date != "" {
			meta["author_date"] = it.Commit.Author.Date
		}
		if login != "" {
			meta["author_login"] = login
		}
		if it.Commit.Author.Name != "" {
			meta["author_name"] = it.Commit.Author.Name
		}
		evs = append(evs, models.Evidence{
			Module: "email", Source: "github", Kind: "commit", Label: "GitHub public commit",
			Value: value, URL: it.HTMLURL, Snippet: helpers.Truncate(snippet, 240),
			CollectedAt: now, Confidence: models.ConfidenceHigh,
			Reasons: []string{"GitHub commit search API returned a public commit whose author email matches the target address"},
			Notes:   "Commit author emails are self-reported Git metadata and can be unverified or spoofed; treat as a lead, not proof of ownership.",
			Attributes: models.EvidenceAttributes{
				Query: email, QueryOrigin: origin, Username: login,
				DisplayName: strings.TrimSpace(it.Commit.Author.Name),
				ProfileURL:  profileURL, Verification: "api",
			},
			Metadata: meta,
		})
	}
	if len(evs) == 0 {
		note := "no public commits matched this author email"
		if ignoredNonPublic > 0 {
			note += fmt.Sprintf(" (%d private/internal commit(s) ignored)", ignoredNonPublic)
		}
		return providerResult{sources: []models.SourceRun{{Source: "github:commits", Status: "not_found", Note: note}}}
	}
	note := fmt.Sprintf("%d public commit(s) returned", len(evs))
	if ignoredNonPublic > 0 {
		note += fmt.Sprintf(" (%d private/internal commit(s) ignored)", ignoredNonPublic)
	}
	if total > len(evs)+ignoredNonPublic {
		note += fmt.Sprintf(" (of %d total matches on GitHub; public results capped at %d)", total, want)
	}
	return providerResult{
		evidence: evs,
		sources:  []models.SourceRun{{Source: "github:commits", Status: "ok", Results: len(evs), Note: note}},
	}
}

// commitRepositoryIsPublic reports whether GitHub's own API metadata marks the
// commit's repository as public. Anything private, internal or otherwise
// non-public is excluded regardless of token permissions.
func commitRepositoryIsPublic(it collectors.GitHubCommitItem) bool {
	if it.Repository.Private {
		return false
	}
	vis := strings.ToLower(strings.TrimSpace(it.Repository.Visibility))
	return vis == "" || vis == "public"
}

func providerErrorSource(source string, err error) models.SourceRun {
	var rl *collectors.GitHubRateLimitError
	if errors.As(err, &rl) {
		return models.SourceRun{Source: source, Status: "rate_limited", Note: rl.Error()}
	}
	code := collectors.StatusCode(err)
	switch code {
	case http.StatusTooManyRequests:
		return models.SourceRun{Source: source, Status: "rate_limited", Note: "upstream rate limit (HTTP 429)"}
	case http.StatusUnauthorized, http.StatusForbidden:
		return models.SourceRun{Source: source, Status: "blocked", Note: fmt.Sprintf("upstream refused request (HTTP %d)", code)}
	}
	return models.SourceRun{Source: source, Status: "error", Note: helpers.Truncate(err.Error(), 160)}
}
