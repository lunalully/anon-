package fingerprint

import (
	"net/http"
	"testing"
)

func TestDetectWAF(t *testing.T) {
	h := http.Header{}
	h.Set("cf-mitigated", "challenge")
	if blocked, reason := DetectWAF(403, h, nil); !blocked || reason == "" {
		t.Errorf("cf-mitigated challenge not detected: %v %q", blocked, reason)
	}
	h2 := http.Header{}
	h2.Set("Server", "ddos-guard")
	if blocked, _ := DetectWAF(403, h2, nil); !blocked {
		t.Error("ddos-guard 403 not detected")
	}
	if blocked, reason := DetectWAF(200, http.Header{}, []byte(`<html><head><title>Just a moment...</title></head></html>`)); !blocked || reason == "" {
		t.Errorf("cloudflare body challenge not detected: %v %q", blocked, reason)
	}
	if blocked, reason := DetectWAF(200, http.Header{}, []byte(`<html><head><title>Checking your browser - reCAPTCHA</title></head></html>`)); !blocked || reason == "" {
		t.Errorf("reCAPTCHA browser check not detected: %v %q", blocked, reason)
	}
	if blocked, reason := DetectWAF(200, http.Header{}, []byte(`<html><title>LinkedIn Login, Sign in</title></html>`)); !blocked || reason == "" {
		t.Errorf("LinkedIn login wall not detected: %v %q", blocked, reason)
	}
	if blocked, _ := DetectWAF(200, http.Header{}, []byte(`<html><title>Normal profile</title><body>Hello world</body></html>`)); blocked {
		t.Error("normal page flagged as WAF")
	}
	if blocked, _ := DetectWAF(404, http.Header{}, []byte(`<html><title>404 Not Found</title></html>`)); blocked {
		t.Error("ordinary 404 should not be classified as WAF")
	}
	// Large bodies are scanned only in the prefix; markers far beyond the
	// prefix do not trigger.
	big := make([]byte, 270*1024)
	copy(big, []byte("<html><body>normal</body></html>"))
	copy(big[len(big)-100:], []byte(`<title>Just a moment...</title>`))
	if blocked, _ := DetectWAF(200, http.Header{}, big); blocked {
		t.Error("marker after scan prefix should not trigger")
	}
}

func TestEmailDomainClass(t *testing.T) {
	cases := map[string]string{
		"gmail.com":      "free webmail",
		"GMAIL.COM":      "free webmail",
		"mailinator.com": "disposable/throwaway",
		"example.org":    "custom/other",
		"":               "custom/other",
		"uol.com.br":     "free webmail",
		"tempr.email":    "disposable/throwaway",
		"sub.gmail.com":  "custom/other",
	}
	for in, want := range cases {
		if got := EmailDomainClass(in); got != want {
			t.Errorf("EmailDomainClass(%q) = %q, want %q", in, got, want)
		}
	}
}
