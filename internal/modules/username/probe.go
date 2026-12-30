package username

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/lunalully/anon-/internal/collectors"
	"github.com/lunalully/anon-/internal/fingerprint"
	"github.com/lunalully/anon-/internal/normalizer"
	"github.com/lunalully/anon-/internal/parser"
	"github.com/lunalully/anon-/pkg/helpers"
	"github.com/lunalully/anon-/pkg/models"
)

const maxProbeBody int64 = 512 << 10

// probeOutcome is the result of evaluating one site for one username.
type probeOutcome struct {
	Status   string // found, not_found, skipped, blocked, rate_limited, uncertain, error, cancelled
	Evidence *models.Evidence
	Source   models.SourceRun
}

func newOutcome(status, source, note string) probeOutcome {
	return probeOutcome{
		Status: status,
		Source: models.SourceRun{Source: source, Status: status, Note: note},
	}
}

// isAuthwallURL reports whether a final URL is a login/authwall/checkpoint
// interstitial rather than a public profile. Such redirects must never be
// counted as profile evidence.
func isAuthwallURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	p := strings.ToLower(u.Path)
	trimmed := strings.TrimSuffix(p, "/")
	host := strings.ToLower(u.Hostname())
	if strings.HasPrefix(host, "authwall.") || strings.Contains(host, "checkpoint.") {
		return true
	}
	if trimmed == "/login" || trimmed == "/signin" || trimmed == "/sign-in" {
		return true
	}
	for _, marker := range []string{"/authwall", "/checkpoint/", "/uas/login", "/login/", "/signin", "/sign-in"} {
		if strings.Contains(p, marker) {
			return true
		}
	}
	return false
}

func hasInt(list []int, n int) bool {
	for _, v := range list {
		if v == n {
			return true
		}
	}
	return false
}

func interpolateJSON(v any, username string) any {
	switch x := v.(type) {
	case string:
		return strings.ReplaceAll(x, "{}", username)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = interpolateJSON(val, username)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = interpolateJSON(val, username)
		}
		return out
	default:
		return v
	}
}

// matchesErrorURL reports whether a redirect Location matches the manifest's
// documented not-found redirect target, with "{}" substituted by username.
func matchesErrorURL(location, template, username, base string) bool {
	location = strings.TrimSpace(location)
	template = strings.TrimSpace(template)
	if location == "" || template == "" {
		return false
	}
	loc, err := url.Parse(location)
	if err != nil {
		return false
	}
	if !loc.IsAbs() {
		baseURL, err := url.Parse(base)
		if err != nil {
			return false
		}
		loc = baseURL.ResolveReference(loc)
	}
	exp := strings.ReplaceAll(template, "{}", username)
	if !strings.Contains(exp, "://") {
		exp = "https://" + exp
	}
	eu, err := url.Parse(exp)
	if err != nil || loc.Host == "" || eu.Host == "" {
		return false
	}
	normHost := func(h string) string {
		return strings.TrimPrefix(strings.ToLower(h), "www.")
	}
	if normHost(loc.Host) != normHost(eu.Host) {
		return false
	}
	ep := strings.TrimSuffix(eu.Path, "/")
	lp := strings.TrimSuffix(loc.Path, "/")
	if ep == "" {
		return true
	}
	return strings.EqualFold(lp, ep)
}

func sanitizeNote(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if i := strings.Index(s, "://"); i >= 0 {
		// Defensive: network errors from the shared client never contain URLs,
		// but keep notes free of accidental endpoint disclosure.
		s = s[:i] + "[redacted]"
	}
	return helpers.Truncate(s, max)
}

func (m *Module) probeSite(ctx context.Context, username, origin string, site Site) probeOutcome {
	source := slugify(site.Name)
	if site.regex != nil && !site.regex.MatchString(username) {
		return newOutcome("skipped", source, "username does not satisfy the site's documented pattern")
	}
	hasMsg := site.HasErrorType("message")
	hasStatus := site.HasErrorType("status_code")
	hasRespURL := site.HasErrorType("response_url")
	if !hasMsg && !hasStatus && !hasRespURL {
		return newOutcome("skipped", source, "no supported detection rule")
	}

	method := strings.ToUpper(strings.TrimSpace(site.RequestMethod))
	if method == "" {
		if hasStatus && !hasMsg && !hasRespURL {
			method = http.MethodHead
		} else {
			method = http.MethodGet
		}
	}
	if method == http.MethodHead && (hasMsg || hasRespURL) {
		method = http.MethodGet
	}

	probeTemplate := site.URLProbe
	if probeTemplate == "" {
		probeTemplate = site.URL
	}
	probeURL := strings.ReplaceAll(probeTemplate, "{}", username)
	displayURL, okDisplay := helpers.AbsoluteHTTPURL(strings.ReplaceAll(site.URL, "{}", username))
	if _, ok := helpers.AbsoluteHTTPURL(probeURL); !ok || !okDisplay {
		return newOutcome("error", source, "manifest contains an invalid or non-http(s) URL")
	}

	var headers map[string]string
	var reqBody []byte
	if len(site.RequestPayload) > 0 {
		b, err := json.Marshal(interpolateJSON(site.RequestPayload, username))
		if err != nil {
			return newOutcome("error", source, "could not encode documented request payload")
		}
		reqBody = b
		headers = map[string]string{"Content-Type": "application/json", "Accept": "application/json"}
	}
	noRedirect := hasRespURL

	do := func(verb string) (*collectors.Response, error) {
		return m.client.Do(ctx, probeURL, collectors.RequestOptions{
			Method:       verb,
			Headers:      headers,
			Body:         reqBody,
			NoRedirect:   noRedirect,
			Cache:        verb == http.MethodGet,
			MaxBodyBytes: maxProbeBody,
		})
	}

	resp, err := do(method)
	if err == nil && method == http.MethodHead && (resp.Status == http.StatusMethodNotAllowed || resp.Status == http.StatusNotImplemented) {
		method = http.MethodGet
		resp, err = do(method)
	}
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return newOutcome("cancelled", source, "cancelled")
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return newOutcome("error", source, "request timed out")
		}
		return newOutcome("error", source, sanitizeNote(err.Error(), 180))
	}

	out := probeOutcome{Status: "not_found"}
	out.Source = models.SourceRun{Source: source}
	status := resp.Status

	// 1. Documented missing-user status codes win over generic handling.
	if hasInt(site.ErrorCode, status) {
		out.Source.Status = "not_found"
		out.Source.Note = fmt.Sprintf("HTTP %d is listed as the site's missing-user response", status)
		return out
	}
	// 2. Bot-protection / refusal pages are never evidence.
	if blocked, reason := fingerprint.DetectWAF(status, resp.Header, resp.Body); blocked {
		out.Status = "blocked"
		out.Source.Status = "blocked"
		out.Source.Note = reason
		return out
	}
	if isAuthwallURL(resp.FinalURL) && resp.FinalURL != probeURL {
		out.Status = "blocked"
		out.Source.Status = "blocked"
		out.Source.Note = "redirected to an authentication/challenge wall (" + helpers.HostFromURL(resp.FinalURL) + ")"
		return out
	}
	switch {
	case status == http.StatusTooManyRequests:
		out.Status = "rate_limited"
		out.Source.Status = "rate_limited"
		out.Source.Note = "HTTP 429 rate limit"
		return out
	case status == 999:
		out.Status = "blocked"
		out.Source.Status = "blocked"
		out.Source.Note = "HTTP 999 (automated-access refusal, e.g. LinkedIn authwall)"
		return out
	case status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusProxyAuthRequired:
		out.Status = "blocked"
		out.Source.Status = "blocked"
		out.Source.Note = fmt.Sprintf("HTTP %d (refused; not treated as evidence)", status)
		return out
	case status == http.StatusUnavailableForLegalReasons:
		out.Status = "blocked"
		out.Source.Status = "blocked"
		out.Source.Note = "HTTP 451 unavailable for legal reasons"
		return out
	case status >= 500:
		out.Status = "error"
		out.Source.Status = "error"
		out.Source.Note = fmt.Sprintf("upstream server error (HTTP %d)", status)
		return out
	}

	// 3. Redirect-based checks deliberately do not follow redirects.
	if hasRespURL && status >= 300 && status < 400 {
		loc := resp.Header.Get("Location")
		if matchesErrorURL(loc, site.ErrorURL, username, probeURL) {
			out.Source.Status = "not_found"
			out.Source.Note = fmt.Sprintf("HTTP %d redirected to the documented missing-user target", status)
			return out
		}
		out.Status = "uncertain"
		out.Source.Status = "uncertain"
		out.Source.Note = fmt.Sprintf("HTTP %d redirect did not match the documented missing-user URL", status)
		return out
	}

	// 4. Any remaining non-2xx response is treated as "not found".
	if status < 200 || status >= 300 {
		out.Source.Status = "not_found"
		out.Source.Note = fmt.Sprintf("HTTP %d", status)
		return out
	}

	// 5. Missing-content markers on a 2xx page mean the profile is absent.
	reasonList := make([]string, 0, 3)
	verification := "status_rule"
	confidence := models.ConfidenceLow
	if hasMsg {
		for _, marker := range site.ErrorMsg {
			if marker != "" && bytes.Contains(resp.Body, []byte(marker)) {
				out.Source.Status = "not_found"
				out.Source.Note = "response contained the site's documented missing-user marker"
				return out
			}
		}
		verification = "content_rule"
		confidence = models.ConfidenceMedium
		reasonList = append(reasonList, fmt.Sprintf("HTTP %d and none of the site's documented missing-profile markers were present", status))
	}
	if hasStatus {
		reasonList = append(reasonList, fmt.Sprintf("HTTP %d matches the site's success status", status))
	}
	if hasRespURL {
		reasonList = append(reasonList, fmt.Sprintf("HTTP %d without the documented missing-user redirect", status))
		if !hasMsg {
			verification = "redirect_rule"
		}
	}

	// 6. Guard against soft redirects off the target's registrable domain
	// (for example a redirect to a login or parked page returning 200).
	if resp.FinalURL != "" {
		if finalHost := helpers.HostFromURL(resp.FinalURL); finalHost != "" {
			expectedDomain := normalizer.RegistrableDomain(helpers.HostFromURL(probeURL))
			mainDomain := normalizer.RegistrableDomain(helpers.HostFromURL(site.URLMain))
			finalDomain := normalizer.RegistrableDomain(finalHost)
			if finalDomain != expectedDomain && (mainDomain == "" || finalDomain != mainDomain) {
				out.Status = "uncertain"
				out.Source.Status = "uncertain"
				out.Source.Note = "probe redirected to a different registrable domain (" + finalHost + ")"
				return out
			}
		}
	}

	snippet := helpers.Truncate(parser.ExtractTitle(resp.Body), 160)
	notes := "Automated public-page probe. Review the original URL before relying on it; shared usernames are common."
	evidence := &models.Evidence{
		Module:      "username",
		Source:      source,
		Kind:        "profile",
		Label:       site.Name,
		Value:       username,
		URL:         displayURL,
		HTTPStatus:  status,
		CollectedAt: time.Now().UTC(),
		Snippet:     snippet,
		Confidence:  confidence,
		Reasons:     reasonList,
		Notes:       notes,
		Attributes: models.EvidenceAttributes{
			Query:        username,
			QueryOrigin:  origin,
			Username:     username,
			ProfileURL:   displayURL,
			Verification: verification,
		},
		Metadata: map[string]string{
			"platform":  site.Name,
			"rule":      strings.Join(site.ErrorType, "+"),
			"method":    method,
			"final_url": resp.FinalURL,
		},
	}
	out.Status = "found"
	out.Evidence = evidence
	out.Source.Status = "ok"
	out.Source.Results = 1
	out.Source.Note = strings.Join(reasonList, "; ")
	return out
}
