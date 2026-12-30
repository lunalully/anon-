// Package fingerprint contains conservative heuristics used to avoid false
// positives: bot-protection challenge detection and email-domain classes.
package fingerprint

import (
	"net/http"
	"strings"
)

// wafBodyMarkers are challenge/block page fragments served with HTTP 200+ by
// bot-protection layers. They are intentionally specific to challenge pages,
// not generic words such as "captcha" that appear on normal pages.
var wafBodyMarkers = []struct {
	marker string
	label  string
}{
	{"<title>Just a moment...</title>", "Cloudflare challenge"},
	{"Checking your browser - reCAPTCHA", "reCAPTCHA browser check"},
	{"<title>LinkedIn Login, Sign in", "LinkedIn login/auth wall"},
	{"/authwall", "authentication wall redirect"},
	{"window._cf_chl_opt", "Cloudflare challenge"},
	{"/cdn-cgi/challenge-platform/", "Cloudflare challenge"},
	{"<title>Client Challenge</title>", "bot challenge page"},
	{"AwsWafIntegration.forceRefreshToken", "AWS WAF challenge"},
	{"perimeterxIdentifiers", "PerimeterX challenge"},
	{`name="jsc_token"`, "Reddit JS challenge"},
	{"POW_CHALLENGE_DATA", "proof-of-work challenge"},
	{"onCaptchaScriptLoaded()", "Yandex SmartCaptcha challenge"},
	{"<title>Security Verification</title>", "security verification page"},
	{"<title>DDoS-Guard</title>", "DDoS-Guard challenge"},
	{"Checking your browser before accessing", "browser check page"},
	{"Please enable JavaScript and cookies to continue", "JavaScript challenge"},
	{"<title>Access Denied</title>", "access denied page"},
	{"<title>403 Forbidden</title>", "forbidden page"},
}

// DetectWAF reports whether a response looks like a bot-protection or refusal
// page rather than a genuine profile page. It errs on the side of marking a
// probe uncertain so blocked responses never become false positives.
func DetectWAF(status int, header http.Header, body []byte) (bool, string) {
	if header != nil {
		if strings.EqualFold(strings.TrimSpace(header.Get("cf-mitigated")), "challenge") {
			return true, "Cloudflare challenge (cf-mitigated header)"
		}
		if strings.Contains(strings.ToLower(header.Get("Server")), "ddos-guard") && status >= 400 {
			return true, "DDoS-Guard block"
		}
	}
	if len(body) == 0 {
		return false, ""
	}
	// 1 MiB responses are already bounded by the HTTP client, but only scan the
	// first 256 KiB: challenge markers live near the top of the document.
	text := string(body)
	if len(text) > 256*1024 {
		text = text[:256*1024]
	}
	lower := strings.ToLower(text)
	for _, m := range wafBodyMarkers {
		if strings.Contains(text, m.marker) || strings.Contains(lower, strings.ToLower(m.marker)) {
			return true, m.label
		}
	}
	return false, ""
}
