package helpers

import (
	"strings"
	"testing"
	"time"
)

func TestRedactURL(t *testing.T) {
	got := RedactURL("https://user:pass@example.com/search?q=luna&api_key=SECRET&access_token=TOK&x=1")
	for _, secret := range []string{"SECRET", "TOK", "pass"} {
		if strings.Contains(got, secret) {
			t.Errorf("RedactURL leaked %q: %s", secret, got)
		}
	}
	if !strings.Contains(got, "q=luna") || !strings.Contains(got, "REDACTED") {
		t.Errorf("RedactURL unexpected: %s", got)
	}
}

func TestAbsoluteHTTPURL(t *testing.T) {
	cases := map[string]string{
		"https://example.com/a": "https://example.com/a",
		"example.com":           "https://example.com",
		"http://example.com/b":  "http://example.com/b",
	}
	for in, want := range cases {
		got, ok := AbsoluteHTTPURL(in)
		if !ok || got != want {
			t.Errorf("AbsoluteHTTPURL(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "javascript:alert(1)", "ftp://example.com", "//example.com", "http://"} {
		if got, ok := AbsoluteHTTPURL(in); ok {
			t.Errorf("AbsoluteHTTPURL(%q) = %q, want rejection", in, got)
		}
	}
}

func TestSafeFileName(t *testing.T) {
	cases := map[string]string{
		"Luna Example":      "luna-example",
		"../../etc/passwd":  "etc-passwd",
		"inv_20261230t1200": "inv_20261230t1200",
		"":                  "anon",
		"a/b\\c?d":          "a-b-c-d",
	}
	for in, want := range cases {
		if got := SafeFileName(in); got != want {
			t.Errorf("SafeFileName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := SafeFileName(strings.Repeat("a", 100)); len(got) > 64 {
		t.Errorf("SafeFileName too long: %d", len(got))
	}
}

func TestIDsAndHashes(t *testing.T) {
	id := NewID("inv")
	if !strings.HasPrefix(id, "inv_") || strings.Contains(id, "T") {
		t.Errorf("NewID format unexpected: %q", id)
	}
	if len(ShortHash("abc", 8)) != 8 || ShortHash("abc", 8) != ShortHash("abc", 8) {
		t.Error("ShortHash not deterministic")
	}
	if ShortHash("abc", 0) != SHA256Hex("abc") {
		t.Error("ShortHash n=0 should return full hash")
	}
}

func TestTextHelpers(t *testing.T) {
	if got := Truncate("a  b\n c", 3); got != "a…" {
		t.Errorf("Truncate = %q", got)
	}
	if got := Truncate("hello", 10); got != "hello" {
		t.Errorf("Truncate short = %q", got)
	}
	if got := UniqueStrings([]string{"b", "a", "b", "", "a", "c"}); len(got) != 3 || got[0] != "b" || got[2] != "c" {
		t.Errorf("UniqueStrings = %#v", got)
	}
	if got := HostFromURL("https://Sub.Example.com:8443/x"); got != "sub.example.com" {
		t.Errorf("HostFromURL = %q", got)
	}
	if got := HumanDuration(1500 * time.Millisecond); got != "1.5s" {
		t.Errorf("HumanDuration = %q", got)
	}
}
