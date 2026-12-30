package username

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lunalully/anon-/internal/collectors"
	"github.com/lunalully/anon-/internal/config"
	"github.com/lunalully/anon-/internal/core"
	"github.com/lunalully/anon-/pkg/models"
)

func testModule(t *testing.T, ds *Dataset) *Module {
	t.Helper()
	client := collectors.NewClient(nil, time.Hour, 3*time.Second)
	client.Limiter = collectors.NewHostLimiter(8, 0)
	return &Module{cfg: config.Default(), client: client, dataset: ds}
}

func TestEmbeddedDatasetAndCuratedSites(t *testing.T) {
	ds, err := LoadDataset("")
	if err != nil {
		t.Fatal(err)
	}
	if len(ds.Sites) < 400 {
		t.Fatalf("unexpectedly small embedded dataset: %d", len(ds.Sites))
	}
	if ds.NativeSkipped < 4 {
		t.Errorf("native duplicates not skipped: %d", ds.NativeSkipped)
	}
	if ds.ExcludedSkipped < 2 {
		t.Errorf("excluded sites not skipped: %d", ds.ExcludedSkipped)
	}
	for _, native := range []string{"GitHub", "GitLab", "HackerNews", "Keybase", "Discord", "Holopin"} {
		if _, ok := ds.Lookup(native); ok {
			t.Errorf("native/excluded site %q should not be in the dataset", native)
		}
	}
	if _, ok := ds.Lookup("reddit"); !ok {
		t.Error("case-insensitive lookup failed for reddit")
	}
	li, ok := ds.Lookup("LinkedIn")
	if !ok {
		t.Fatal("LinkedIn missing from embedded manifest")
	}
	if li.regex == nil || !li.regex.MatchString("luna-example_1") || li.regex.MatchString("luna.example") || li.regex.MatchString("ab") {
		t.Errorf("LinkedIn slug pattern override wrong: %v", li.regex)
	}
	if sel := ds.SelectSites(nil, false, false, 0); len(sel.Sites) == 0 {
		t.Error("empty fast selection")
	} else {
		foundLI := false
		for _, s := range sel.Sites {
			if s.Name == "LinkedIn" {
				foundLI = true
			}
		}
		if !foundLI {
			t.Error("LinkedIn should be part of the curated fast set")
		}
	}
	if _, ok := ds.Lookup("hacker-news"); ok {
		t.Error("unexpected dataset hit for hacker-news")
	}
	if len(CuratedSites) < 30 {
		t.Errorf("curated site list unexpectedly small: %d", len(CuratedSites))
	}
	for _, name := range CuratedSites {
		site, ok := ds.Lookup(name)
		if !ok {
			t.Errorf("curated site %q missing from embedded manifest", name)
			continue
		}
		if site.IsAdult() {
			t.Errorf("curated site %q is marked NSFW", name)
		}
		if site.regex == nil && site.RegexCheck != "" {
			// Some upstream patterns use lookahead; those are documented and allowed.
			t.Logf("curated site %q has an upstream regex unsupported by RE2 (ignored): %s", name, site.RegexCheck)
		}
	}
}

func TestCustomDatasetErrorsAndSelection(t *testing.T) {
	if _, err := LoadDataset("/no/such/file.json"); err == nil {
		t.Error("expected error for missing custom dataset")
	}
	if _, err := ParseDataset([]byte("not json")); err == nil {
		t.Error("expected parse error")
	}
	ds, err := LoadDataset("")
	if err != nil {
		t.Fatal(err)
	}
	fast := ds.SelectSites(nil, false, false, 0)
	if len(fast.Sites) == 0 || len(fast.Sites) > len(CuratedSites) {
		t.Fatalf("fast selection wrong: %d", len(fast.Sites))
	}
	for _, s := range fast.Sites {
		if s.IsAdult() {
			t.Errorf("adult site in fast selection: %s", s.Name)
		}
	}
	deep := ds.SelectSites(nil, true, false, 0)
	if len(deep.Sites) < 400 {
		t.Errorf("deep selection too small: %d", len(deep.Sites))
	}
	// Verify NSFW handling using a site the manifest marks NSFW.
	var nsfwName string
	for _, s := range ds.Sites {
		if s.IsAdult() {
			nsfwName = s.Name
			break
		}
	}
	if nsfwName == "" {
		t.Skip("no NSFW sites in manifest")
	}
	sel := ds.SelectSites([]string{nsfwName}, false, false, 0)
	if len(sel.Sites) != 0 || len(sel.NSFW) != 1 {
		t.Errorf("NSFW filtering failed: sites=%d nsfw=%v", len(sel.Sites), sel.NSFW)
	}
	sel = ds.SelectSites([]string{nsfwName}, false, true, 0)
	if len(sel.Sites) != 1 {
		t.Errorf("includeNSFW did not include site: %+v", sel)
	}
	sel = ds.SelectSites([]string{"Reddit", "reddit", "nope"}, false, false, 0)
	if len(sel.Sites) != 1 || len(sel.Missing) != 1 || sel.Missing[0] != "nope" {
		t.Errorf("explicit selection wrong: %+v", sel)
	}
	if got := ds.SelectSites(nil, true, false, 5); len(got.Sites) != 5 {
		t.Errorf("maxSites not applied: %d", len(got.Sites))
	}
}

func testSite(name, rawURL, errorType string, errorMsg string) Site {
	s := Site{Name: name, URL: rawURL, ErrorType: StringList{errorType}, UsernameClaimed: "alice"}
	if errorMsg != "" {
		s.ErrorMsg = StringList{errorMsg}
	}
	return s
}

func TestProbeSiteRulesAndProtections(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/status/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/alice") {
			w.WriteHeader(200)
		} else {
			w.WriteHeader(404)
		}
	})
	mux.HandleFunc("/message/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/alice") {
			_, _ = w.Write([]byte(`<html><title>Alice profile</title><body>Hello</body></html>`))
		} else {
			_, _ = w.Write([]byte(`<html><title>Site</title><body>User not found</body></html>`))
		}
	})
	mux.HandleFunc("/waf/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><head><title>Just a moment...</title></head></html>`))
	})
	mux.HandleFunc("/redir/missing", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("missing")) })
	mux.HandleFunc("/redir/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/alice") {
			_, _ = w.Write([]byte("profile"))
			return
		}
		http.Redirect(w, r, "/redir/missing", http.StatusFound)
	})
	mux.HandleFunc("/limited/", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(429) })
	mux.HandleFunc("/li999/", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(999) })
	mux.HandleFunc("/licaptcha/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><head><title>Checking your browser - reCAPTCHA</title></head></html>`))
	})
	mux.HandleFunc("/authstart/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/authwall?session=abc", http.StatusFound)
	})
	mux.HandleFunc("/authwall", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><title>Sign in</title><body>Join now</body></html>`))
	})
	mux.HandleFunc("/broken/", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(502) })
	mux.HandleFunc("/forbidden/", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403) })
	mux.HandleFunc("/head405/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(405)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/alice") {
			_, _ = w.Write([]byte("ok"))
		} else {
			w.WriteHeader(404)
		}
	})
	mux.HandleFunc("/post/", func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]string
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if r.Method == http.MethodPost && payload["username"] == "alice" {
			_, _ = w.Write([]byte(`{"found":true}`))
		} else if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"error":"missing"}`))
		} else {
			w.WriteHeader(400)
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	m := testModule(t, &Dataset{})
	ctx := context.Background()
	base := srv.URL

	// status_code, HEAD 200 = found (LOW confidence rule)
	out := m.probeSite(ctx, "alice", models.OriginPrimary, testSite("Status", base+"/status/{}", "status_code", ""))
	if out.Status != "found" || out.Evidence == nil || out.Evidence.Confidence != models.ConfidenceLow || out.Evidence.Attributes.Verification != "status_rule" {
		t.Errorf("status found outcome = %+v evidence=%+v", out, out.Evidence)
	}
	out = m.probeSite(ctx, "bob", models.OriginPrimary, testSite("Status", base+"/status/{}", "status_code", ""))
	if out.Status != "not_found" || out.Evidence != nil {
		t.Errorf("status not found outcome = %+v", out)
	}

	// message rule: missing marker -> not found; absent -> found MEDIUM
	msgSite := testSite("Message", base+"/message/{}", "message", "User not found")
	out = m.probeSite(ctx, "bob", models.OriginPrimary, msgSite)
	if out.Status != "not_found" {
		t.Errorf("message marker should mean not_found: %+v", out)
	}
	out = m.probeSite(ctx, "alice", models.OriginPrimary, msgSite)
	if out.Status != "found" || out.Evidence == nil || out.Evidence.Confidence != models.ConfidenceMedium || out.Evidence.Attributes.Verification != "content_rule" {
		t.Errorf("message found outcome = %+v", out)
	}
	if out.Evidence != nil && !strings.Contains(out.Evidence.Snippet, "Alice profile") {
		t.Errorf("profile title not captured: %q", out.Evidence.Snippet)
	}

	// WAF challenge, rate limit, server error, refusal
	if out = m.probeSite(ctx, "alice", models.OriginPrimary, testSite("WAF", base+"/waf/{}", "message", "User not found")); out.Status != "blocked" || out.Evidence != nil {
		t.Errorf("WAF outcome = %+v", out)
	}
	if out = m.probeSite(ctx, "alice", models.OriginPrimary, testSite("Limited", base+"/limited/{}", "status_code", "")); out.Status != "rate_limited" {
		t.Errorf("429 outcome = %+v", out)
	}
	if out = m.probeSite(ctx, "alice", models.OriginPrimary, testSite("Broken", base+"/broken/{}", "status_code", "")); out.Status != "error" {
		t.Errorf("502 outcome = %+v", out)
	}
	if out = m.probeSite(ctx, "alice", models.OriginPrimary, testSite("Forbidden", base+"/forbidden/{}", "status_code", "")); out.Status != "blocked" {
		t.Errorf("403 outcome = %+v", out)
	}
	forbiddenMissing := testSite("ForbiddenMissing", base+"/forbidden/{}", "status_code", "")
	forbiddenMissing.ErrorCode = IntList{403}
	if out = m.probeSite(ctx, "alice", models.OriginPrimary, forbiddenMissing); out.Status != "not_found" {
		t.Errorf("documented 403 missing-user code should be not_found: %+v", out)
	}

	// LinkedIn-style refusals: HTTP 999, reCAPTCHA browser check, authwall redirect.
	out = m.probeSite(ctx, "alice", models.OriginPrimary, testSite("LinkedIn999", base+"/li999/{}", "status_code", ""))
	if out.Status != "blocked" || out.Evidence != nil || !strings.Contains(out.Source.Note, "999") {
		t.Errorf("HTTP 999 outcome = %+v", out)
	}
	captchaSite := testSite("LinkedInCaptcha", base+"/licaptcha/{}", "status_code", "")
	captchaSite.RequestMethod = "GET" // LinkedIn uses GET, so the challenge body is inspected
	out = m.probeSite(ctx, "alice", models.OriginPrimary, captchaSite)
	if out.Status != "blocked" || out.Evidence != nil || !strings.Contains(strings.ToLower(out.Source.Note), "recaptcha") {
		t.Errorf("reCAPTCHA browser check outcome = %+v", out)
	}
	out = m.probeSite(ctx, "alice", models.OriginPrimary, testSite("Authwall", base+"/authstart/{}", "status_code", ""))
	if out.Status != "blocked" || out.Evidence != nil || !strings.Contains(out.Source.Note, "authentication") {
		t.Errorf("authwall redirect outcome = %+v", out)
	}

	// response_url redirects are not followed and are matched against errorUrl.
	redirSite := testSite("Redirect", base+"/redir/{}", "response_url", "")
	redirSite.ErrorURL = base + "/redir/missing"
	out = m.probeSite(ctx, "alice", models.OriginPrimary, redirSite)
	if out.Status != "found" || out.Evidence == nil {
		t.Errorf("response_url found outcome = %+v", out)
	}
	out = m.probeSite(ctx, "bob", models.OriginPrimary, redirSite)
	if out.Status != "not_found" {
		t.Errorf("response_url not-found redirect outcome = %+v", out)
	}

	// HEAD -> GET fallback on 405.
	out = m.probeSite(ctx, "alice", models.OriginPrimary, testSite("HeadFallback", base+"/head405/{}", "status_code", ""))
	if out.Status != "found" || out.Evidence == nil || out.Evidence.Metadata["method"] != "GET" {
		t.Errorf("HEAD fallback outcome = %+v", out)
	}

	// POST JSON payload with interpolation.
	postSite := testSite("PostSite", base+"/post/{}", "message", "missing")
	postSite.RequestMethod = "POST"
	postSite.RequestPayload = map[string]any{"username": "{}"}
	out = m.probeSite(ctx, "alice", models.OriginPrimary, postSite)
	if out.Status != "found" {
		t.Errorf("POST found outcome = %+v", out)
	}
	out = m.probeSite(ctx, "bob", models.OriginPrimary, postSite)
	if out.Status != "not_found" {
		t.Errorf("POST not found outcome = %+v", out)
	}

	// Regex skip.
	regexSite := testSite("Regex", base+"/status/{}", "status_code", "")
	regexSite.RegexCheck = `^a`
	regexSite.regex = regexp.MustCompile(regexSite.RegexCheck)
	out = m.probeSite(ctx, "bob", models.OriginPrimary, regexSite)
	if out.Status != "skipped" {
		t.Errorf("regex mismatch should skip: %+v", out)
	}

	// Invalid URL.
	if out = m.probeSite(ctx, "alice", models.OriginPrimary, testSite("Bad", "ftp://example.com/{}", "status_code", "")); out.Status != "error" {
		t.Errorf("invalid URL outcome = %+v", out)
	}
}

func TestCollectLinkedInBlockedAddsExplanation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(999)
	}))
	defer srv.Close()
	ds, err := ParseDataset([]byte(fmt.Sprintf(`{
		"LinkedIn": {"url": %q, "errorType": "status_code", "request_method": "GET", "username_claimed": "alice"}
	}`, srv.URL+"/in/{}")))
	if err != nil {
		t.Fatal(err)
	}
	m := testModule(t, ds)
	res, err := m.Collect(context.Background(), models.Target{Type: models.TargetUsername, Value: "alice", Origin: models.OriginPrimary}, models.RunOptions{Sites: []string{"LinkedIn"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Evidence) != 0 || len(res.Sources) != 1 {
		t.Fatalf("blocked LinkedIn should yield no evidence: %+v", res)
	}
	if res.Sources[0].Source != "linkedin" || res.Sources[0].Status != "blocked" || !strings.Contains(res.Sources[0].Note, "999") {
		t.Errorf("LinkedIn source run = %+v", res.Sources[0])
	}
	notes := strings.Join(res.Notes, " | ")
	if !strings.Contains(notes, "LinkedIn: direct profile probe refused") || !strings.Contains(notes, "never bypasses LinkedIn") || !strings.Contains(notes, "site:linkedin.com/in") {
		t.Errorf("missing LinkedIn explanation note: %s", notes)
	}
}

func TestMatchesErrorURL(t *testing.T) {
	cases := []struct {
		location, template, username, base string
		want                               bool
	}{
		{"https://www.avizo.cz/", "https://www.avizo.cz/", "alice", "https://www.avizo.cz/alice", true},
		{"https://avizo.cz/", "https://www.avizo.cz/", "alice", "https://www.avizo.cz/alice", true},
		{"https://www.quora.com/profile/alice", "https://www.quora.com/profile/{}", "alice", "https://vk.com/alice", true},
		{"https://www.quora.com/profile/bob", "https://www.quora.com/profile/{}", "alice", "https://vk.com/alice", false},
		{"https://wordpress.com/typo/?subdomain=alice.wordpress.com", "wordpress.com/typo/?subdomain=", "alice", "https://alice.wordpress.com/", true},
		{"https://other.example/", "https://www.avizo.cz/", "alice", "https://www.avizo.cz/alice", false},
		{"", "https://www.avizo.cz/", "alice", "https://www.avizo.cz/alice", false},
	}
	for _, c := range cases {
		if got := matchesErrorURL(c.location, c.template, c.username, c.base); got != c.want {
			t.Errorf("matchesErrorURL(%q, %q) = %v, want %v", c.location, c.template, got, c.want)
		}
	}
}

func TestCollectWithNegativeControl(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/good/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/alice") {
			_, _ = w.Write([]byte(`<html><title>Alice on Good</title><body>Profile</body></html>`))
		} else {
			_, _ = w.Write([]byte(`<html><title>Good</title><body>User not found</body></html>`))
		}
	})
	mux.HandleFunc("/soft/", func(w http.ResponseWriter, r *http.Request) {
		// Soft-404: every username looks identical, with no missing marker.
		_, _ = w.Write([]byte(`<html><title>Explore</title><body>Discover people</body></html>`))
	})
	mux.HandleFunc("/nsfw/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	datasetJSON := fmt.Sprintf(`{
		"Good Site": {"url": %q, "errorType": "message", "errorMsg": "User not found", "username_claimed": "alice"},
		"Soft Site": {"url": %q, "errorType": "message", "errorMsg": "User not found", "username_claimed": "alice"},
		"Adult Site": {"url": %q, "errorType": "status_code", "isNSFW": true, "username_claimed": "alice"}
	}`, srv.URL+"/good/{}", srv.URL+"/soft/{}", srv.URL+"/nsfw/{}")
	ds, err := ParseDataset([]byte(datasetJSON))
	if err != nil {
		t.Fatal(err)
	}
	m := testModule(t, ds)
	ctx := context.Background()

	if _, err := m.Collect(ctx, models.Target{Type: models.TargetUsername, Value: "alice", Origin: models.OriginPrimary}, models.RunOptions{Sites: []string{"nope"}}); err == nil || !strings.Contains(err.Error(), "unknown site") {
		t.Errorf("unknown site error = %v", err)
	}
	if _, err := m.Collect(ctx, models.Target{Type: models.TargetUsername, Value: "alice", Origin: models.OriginPrimary}, models.RunOptions{Sites: []string{"Adult Site"}}); err == nil || !strings.Contains(err.Error(), "NSFW") {
		t.Errorf("NSFW site error = %v", err)
	}
	if _, err := m.Collect(ctx, models.Target{Type: models.TargetPerson, Value: "alice"}, models.RunOptions{}); err == nil {
		t.Error("expected target type error")
	}

	var mu sync.Mutex
	var events []models.ProgressEvent
	pctx := core.WithProgress(ctx, func(ev models.ProgressEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})
	res, err := m.Collect(pctx, models.Target{Type: models.TargetUsername, Value: "alice", Origin: models.OriginPrimary}, models.RunOptions{Sites: []string{"Good Site", "Soft Site"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Evidence) != 1 {
		t.Fatalf("expected only Good Site evidence after negative control, got %d: %+v", len(res.Evidence), res.Evidence)
	}
	ev := res.Evidence[0]
	if ev.Source != "good-site" || ev.Metadata["negative_control"] != "passed" || ev.Attributes.Verification != "content_rule" {
		t.Errorf("evidence = %+v", ev)
	}
	statusBySource := map[string]string{}
	for _, s := range res.Sources {
		statusBySource[s.Source] = s.Status
	}
	if statusBySource["good-site"] != "ok" || statusBySource["soft-site"] != "uncertain" {
		t.Errorf("source statuses = %v", statusBySource)
	}
	if len(events) != 2 {
		t.Errorf("expected 2 progress events, got %d", len(events))
	}
	if len(res.Notes) == 0 || !strings.Contains(strings.Join(res.Notes, " "), "negative-control") {
		t.Errorf("notes missing negative control mention: %v", res.Notes)
	}

	// Pre-canceled context must return the context error and no findings.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = m.Collect(canceled, models.Target{Type: models.TargetUsername, Value: "alice"}, models.RunOptions{Sites: []string{"Good Site"}})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("canceled Collect error = %v", err)
	}
}
