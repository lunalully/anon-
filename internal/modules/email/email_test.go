package email

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lunalully/anon-/internal/collectors"
	"github.com/lunalully/anon-/internal/config"
	"github.com/lunalully/anon-/pkg/models"
)

type fakeResolver struct {
	mx   map[string][]*net.MX
	txt  map[string][]string
	errs map[string]error
}

func (f *fakeResolver) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	if err := f.errs["mx:"+name]; err != nil {
		return nil, err
	}
	return f.mx[name], nil
}

func (f *fakeResolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	if err := f.errs["txt:"+name]; err != nil {
		return nil, err
	}
	return f.txt[name], nil
}

func md5hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

func emailTestSetup(t *testing.T) (*Module, *config.Config, *httptest.Server, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	var hibpHits, gravatarHits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/gravatar/"+md5hex("user@example.com")+".json", func(w http.ResponseWriter, r *http.Request) {
		gravatarHits.Add(1)
		_, _ = w.Write([]byte(`{"entry":[{
			"profile_url":"https://gravatar.com/alicewonder","preferredUsername":"alicewonder","displayName":"Alice Wonder",
			"aboutMe":"Public bio","currentLocation":"Wonderland",
			"urls":[{"title":"Site","value":"https://alice.example"},{"title":"Bad","value":"javascript:alert(1)"}]
		}]}`))
	})
	mux.HandleFunc("/gravatar/", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) })
	mux.HandleFunc("/hibp/breachedaccount/user@example.com", func(w http.ResponseWriter, r *http.Request) {
		hibpHits.Add(1)
		if r.Header.Get("hibp-api-key") != "hibp-secret" {
			w.WriteHeader(401)
			return
		}
		if r.URL.Query().Get("truncateResponse") != "true" {
			t.Errorf("truncateResponse missing: %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`["Adobe","Example Breach"]`))
	})
	mux.HandleFunc("/hibp/breachedaccount/", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) })
	mux.HandleFunc("/search/commits", func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Query().Get("q"), "author-email:") {
			t.Errorf("commit query = %q", r.URL.Query().Get("q"))
		}
		if !strings.Contains(r.URL.Query().Get("q"), "user@example.com") {
			_, _ = w.Write([]byte(`{"total_count":0,"items":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"total_count":2,"items":[{
			"sha":"1234567890abcdef","html_url":"https://github.com/alice/repo/commit/1234567890abcdef",
			"repository":{"full_name":"alice/repo","html_url":"https://github.com/alice/repo"},
			"author":{"login":"alice","html_url":"https://github.com/alice"},
			"commit":{"author":{"name":"Alice","email":"user@example.com","date":"2026-01-02T03:04:05Z"},"message":"feat: add thing\n\nbody text"}
		}]}`))
	})
	srv := httptest.NewServer(mux)

	cfg := config.Default()
	cfg.APIKeys.HIBP = "hibp-secret"
	client := collectors.NewClient(nil, time.Hour, 3*time.Second)
	client.Limiter = collectors.NewHostLimiter(8, 0)
	gh := collectors.NewGitHubClient(client, "gh-token", srv.URL)
	resolver := &fakeResolver{
		mx: map[string][]*net.MX{
			"example.com": {{Host: "mx2.example.com.", Pref: 20}, {Host: "mx1.example.com.", Pref: 10}},
		},
		txt: map[string][]string{
			"example.com":        {"google-site-verification=abc", "v=spf1 include:_spf.example.com ~all"},
			"_dmarc.example.com": {"v=DMARC1; p=quarantine; rua=mailto:dmarc@example.com"},
		},
		errs: map[string]error{},
	}
	m := NewWithDeps(cfg, client, resolver, gh)
	m.gravatarBase = srv.URL + "/gravatar"
	m.hibpBase = srv.URL + "/hibp"
	return m, cfg, srv, &hibpHits, &gravatarHits
}

func TestEmailCollectAllSources(t *testing.T) {
	m, _, srv, hibpHits, _ := emailTestSetup(t)
	defer srv.Close()
	res, err := m.Collect(context.Background(), models.Target{Type: models.TargetEmail, Value: "User@Example.COM", Origin: models.OriginPrimary}, models.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string][]models.Evidence{}
	for _, e := range res.Evidence {
		byKey[e.Source+":"+e.Kind+":"+e.Label] = append(byKey[e.Source+":"+e.Kind+":"+e.Label], e)
	}
	if len(res.Evidence) != 7 {
		t.Fatalf("evidence = %d, want 7; items=%+v", len(res.Evidence), res.Evidence)
	}
	if hibpHits.Load() != 1 {
		t.Errorf("HIBP hits = %d", hibpHits.Load())
	}
	mx := byKey["dns:dns:MX records"]
	if len(mx) != 1 || !strings.HasPrefix(mx[0].Value, "10 mx1.example.com, 20 mx2.example.com") || mx[0].Confidence != models.ConfidenceHigh {
		t.Errorf("MX evidence = %+v", mx)
	}
	spf := byKey["dns:dns:SPF record"]
	if len(spf) != 1 || !strings.HasPrefix(spf[0].Value, "v=spf1") {
		t.Errorf("SPF evidence = %+v", spf)
	}
	dmarc := byKey["dns:dns:DMARC record"]
	if len(dmarc) != 1 || dmarc[0].Metadata["policy"] != "quarantine" {
		t.Errorf("DMARC evidence = %+v", dmarc)
	}
	grav := byKey["gravatar:profile:Gravatar"]
	if len(grav) != 1 || grav[0].URL != "https://gravatar.com/alicewonder" || grav[0].Value != "alicewonder" || grav[0].Confidence != models.ConfidenceHigh {
		t.Errorf("Gravatar evidence = %+v", grav)
	}
	if grav[0].Attributes.Username != "alicewonder" || grav[0].Attributes.DisplayName != "Alice Wonder" || grav[0].Attributes.Website != "https://alice.example" || len(grav[0].Attributes.Links) != 1 {
		t.Errorf("Gravatar attrs = %+v", grav[0].Attributes)
	}
	hibp := byKey["hibp:breach:Have I Been Pwned breach"]
	if len(hibp) != 2 || hibp[0].Value != "Adobe" || hibp[1].Value != "Example Breach" || !strings.Contains(hibp[0].Notes, "did not request") {
		t.Errorf("HIBP evidence = %+v", hibp)
	}
	if !strings.HasPrefix(hibp[0].URL, "https://haveibeenpwned.com/PwnedWebsites#") {
		t.Errorf("HIBP URL = %q", hibp[0].URL)
	}
	commits := byKey["github:commit:GitHub public commit"]
	if len(commits) != 1 || commits[0].Value != "alice/repo@1234567" || commits[0].Attributes.Username != "alice" || commits[0].Attributes.DisplayName != "Alice" {
		t.Errorf("commit evidence = %+v", commits)
	}
	if commits[0].Snippet != "Alice — feat: add thing" || commits[0].Confidence != models.ConfidenceHigh {
		t.Errorf("commit snippet/confidence = %q %s", commits[0].Snippet, commits[0].Confidence)
	}
	notes := strings.Join(res.Notes, " ")
	if !strings.Contains(notes, "custom/other") || !strings.Contains(notes, "No authentication") {
		t.Errorf("notes = %v", res.Notes)
	}
	statuses := map[string]string{}
	for _, s := range res.Sources {
		statuses[s.Source] = s.Status
	}
	for _, src := range []string{"dns:mx", "dns:spf", "dns:dmarc", "gravatar", "hibp", "github:commits"} {
		if statuses[src] != "ok" {
			t.Errorf("source %s status = %q", src, statuses[src])
		}
	}
}

func TestEmailHIBNeedsKeyAndEmptyResults(t *testing.T) {
	m, cfg, srv, hibpHits, _ := emailTestSetup(t)
	defer srv.Close()
	ctx := context.Background()

	// Empty / not found lookups with HIBP key present but no records.
	m.resolver = &fakeResolver{mx: map[string][]*net.MX{}, txt: map[string][]string{}, errs: map[string]error{}}
	res, err := m.Collect(ctx, models.Target{Type: models.TargetEmail, Value: "nobody@example.org"}, models.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Evidence) != 0 {
		t.Fatalf("expected no evidence, got %+v", res.Evidence)
	}
	statuses := map[string]string{}
	for _, s := range res.Sources {
		statuses[s.Source] = s.Status
	}
	for src, want := range map[string]string{"dns:mx": "empty", "dns:spf": "empty", "dns:dmarc": "empty", "gravatar": "not_found", "hibp": "not_found", "github:commits": "not_found"} {
		if statuses[src] != want {
			t.Errorf("source %s = %q, want %q", src, statuses[src], want)
		}
	}

	// Without an API key, HIBP is skipped and never called.
	cfg.APIKeys.HIBP = ""
	before := hibpHits.Load()
	res, err = m.Collect(ctx, models.Target{Type: models.TargetEmail, Value: "user@example.com"}, models.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if hibpHits.Load() != before {
		t.Error("HIBP was called without an API key")
	}
	foundSkip := false
	for _, s := range res.Sources {
		if s.Source == "hibp" && s.Status == "skipped" && strings.Contains(s.Note, "no API key") {
			foundSkip = true
		}
	}
	if !foundSkip {
		t.Errorf("HIBP skip not recorded: %+v", res.Sources)
	}
}

func TestEmailErrorSourcesAndInputValidation(t *testing.T) {
	m, cfg, srv, _, _ := emailTestSetup(t)
	defer srv.Close()
	ctx := context.Background()
	if _, err := m.Collect(ctx, models.Target{Type: models.TargetUsername, Value: "x"}, models.RunOptions{}); err == nil {
		t.Error("expected target type validation error")
	}
	if _, err := m.Collect(ctx, models.Target{Type: models.TargetEmail, Value: "bad"}, models.RunOptions{}); err == nil {
		t.Error("expected email validation error")
	}

	// DNS temporary failures, HIBP 429 and GitHub rate limit degrade per-source.
	m.resolver = &fakeResolver{errs: map[string]error{
		"mx:example.com":         &net.DNSError{Err: "temporary failure", IsTemporary: true},
		"txt:example.com":        errors.New("resolver unavailable"),
		"txt:_dmarc.example.com": &net.DNSError{Err: "no such host", IsNotFound: true},
	}}
	rateLimited := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/hibp/"):
			w.WriteHeader(429)
		case strings.Contains(r.URL.Path, "/search/commits"):
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(403)
		default:
			w.WriteHeader(500)
		}
	}))
	defer rateLimited.Close()
	m.hibpBase = rateLimited.URL + "/hibp"
	m.gravatarBase = rateLimited.URL + "/gravatar"
	m.gh = collectors.NewGitHubClient(m.client, "", rateLimited.URL)
	res, err := m.Collect(ctx, models.Target{Type: models.TargetEmail, Value: "user@example.com"}, models.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	statuses := map[string]string{}
	for _, s := range res.Sources {
		statuses[s.Source] = s.Status
	}
	if statuses["dns:mx"] != "error" || statuses["dns:spf"] != "error" || statuses["dns:dmarc"] != "empty" {
		t.Errorf("DNS statuses wrong: %v", statuses)
	}
	if statuses["hibp"] != "rate_limited" || statuses["github:commits"] != "rate_limited" || statuses["gravatar"] != "error" {
		t.Errorf("HTTP error statuses wrong: %v", statuses)
	}
	if len(res.Evidence) != 0 {
		t.Errorf("unexpected evidence on errors: %+v", res.Evidence)
	}
	_ = cfg
}
