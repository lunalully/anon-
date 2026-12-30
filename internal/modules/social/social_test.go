package social

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lunalully/anon-/internal/collectors"
	"github.com/lunalully/anon-/internal/config"
	"github.com/lunalully/anon-/pkg/models"
)

func newSocialTestModule(t *testing.T) (*Module, *httptest.Server) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/hn/user/alice.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"alice","created":1700000000,"karma":42,"about":"Builder. <a href=\"https://alice.example\">site</a>"}`))
	})
	mux.HandleFunc("/hn/user/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`null`))
	})
	mux.HandleFunc("/gitlab/users", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("username") == "alice" {
			_, _ = w.Write([]byte(`[
				{"id":1,"username":"alice_other","name":"Other","web_url":"https://gitlab.com/alice_other"},
				{"id":2,"username":"Alice","name":"Alice Dev","state":"active","web_url":"https://gitlab.com/alice","created_at":"2024-01-01T00:00:00Z","bio":"Builds tools","location":"Earth","public_email":"Alice@Example.com","website_url":"https://alice.example","organization":"Acme"}
			]`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("/_/api/1.0/user/lookup.json", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("usernames") == "alice" {
			_, _ = w.Write([]byte(`{"status":{"code":0,"name":"OK"},"them":[{
				"id":"kb1",
				"basics":{"username":"alice","username_cased":"Alice","ctime":1700000000},
				"profile":{"full_name":"Alice Keybase","location":"Internet","bio":"Keybase bio","website":"https://alice.example"},
				"proofs_summary":{"by_presentation_group":{
					"github":[{"proof_type":"github","nametag":"alice","state":1,"service_url":"https://github.com/alice","human_url":"https://gist.github.com/x"}],
					"twitter":[{"proof_type":"twitter","nametag":"old","state":0,"service_url":"https://twitter.com/old"}]
				}}
			}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":{"code":0,"name":"OK"},"them":[]}`))
	})
	mux.HandleFunc("/bad/_/api/1.0/user/lookup.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":{"code":205,"name":"Invalid username"},"them":[]}`))
	})
	srv := httptest.NewServer(mux)
	cfg := config.Default()
	client := collectors.NewClient(nil, time.Hour, 3*time.Second)
	client.Limiter = collectors.NewHostLimiter(8, 0)
	m, err := New(cfg, client)
	if err != nil {
		t.Fatal(err)
	}
	m.hnBase = srv.URL + "/hn"
	m.gitlabBase = srv.URL + "/gitlab"
	m.keybaseBase = srv.URL
	return m, srv
}

func TestSocialCollectAllProviders(t *testing.T) {
	m, srv := newSocialTestModule(t)
	defer srv.Close()
	res, err := m.Collect(context.Background(), models.Target{Type: models.TargetUsername, Value: "Alice", Origin: models.OriginPrimary}, models.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Evidence) != 3 {
		t.Fatalf("evidence = %d: %+v", len(res.Evidence), res.Evidence)
	}
	if len(res.Sources) != 3 {
		t.Fatalf("sources = %d", len(res.Sources))
	}
	bySource := map[string]models.Evidence{}
	for _, e := range res.Evidence {
		bySource[e.Source] = e
		if e.Confidence != models.ConfidenceHigh || e.Kind != "profile" || e.Attributes.Verification != "api" {
			t.Errorf("unexpected evidence metadata for %s: %+v", e.Source, e)
		}
		if e.Attributes.Query != "alice" || e.Attributes.QueryOrigin != models.OriginPrimary {
			t.Errorf("query attrs wrong for %s: %+v", e.Source, e.Attributes)
		}
	}
	hn := bySource["hackernews"]
	if hn.URL != "https://news.ycombinator.com/user?id=alice" || hn.Metadata["karma"] != "42" || hn.Attributes.Bio != "Builder. site" || hn.Attributes.Website != "https://alice.example" {
		t.Errorf("HN evidence = %+v", hn)
	}
	gl := bySource["gitlab"]
	if gl.Value != "Alice" || gl.URL != "https://gitlab.com/alice" || gl.Attributes.DisplayName != "Alice Dev" || gl.Attributes.PublicEmail != "alice@example.com" || len(gl.Attributes.Links) != 1 {
		t.Errorf("GitLab evidence = %+v", gl)
	}
	kb := bySource["keybase"]
	if kb.Value != "Alice" || kb.URL != "https://keybase.io/Alice" || kb.Attributes.DisplayName != "Alice Keybase" || kb.Metadata["verified_proofs"] != "1" {
		t.Errorf("Keybase evidence = %+v", kb)
	}
	joined := strings.Join(kb.Attributes.Links, " ")
	if !strings.Contains(joined, "https://github.com/alice") || strings.Contains(joined, "twitter.com/old") {
		t.Errorf("Keybase proofs links wrong: %v", kb.Attributes.Links)
	}
	if !strings.Contains(strings.Join(res.Notes, " "), "3 social API sources") {
		t.Errorf("notes = %v", res.Notes)
	}
}

func TestSocialFiltersAndNotFound(t *testing.T) {
	m, srv := newSocialTestModule(t)
	defer srv.Close()
	ctx := context.Background()
	res, err := m.Collect(ctx, models.Target{Type: models.TargetUsername, Value: "alice"}, models.RunOptions{Sites: []string{"gitlab"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Evidence) != 1 || res.Evidence[0].Source != "gitlab" || len(res.Sources) != 1 {
		t.Fatalf("site filter failed: %+v", res)
	}
	res, err = m.Collect(ctx, models.Target{Type: models.TargetUsername, Value: "nobody"}, models.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Evidence) != 0 || len(res.Sources) != 3 {
		t.Fatalf("not-found should produce no evidence and 3 sources: %+v", res)
	}
	for _, s := range res.Sources {
		if s.Status != "not_found" {
			t.Errorf("source %s status = %s, want not_found", s.Source, s.Status)
		}
	}
	if _, err := m.Collect(ctx, models.Target{Type: models.TargetEmail, Value: "a@b.com"}, models.RunOptions{}); err == nil {
		t.Error("expected target type error")
	}

	// Keybase non-zero status becomes an error source while other providers work.
	m.keybaseBase = srv.URL + "/bad"
	res, err = m.Collect(ctx, models.Target{Type: models.TargetUsername, Value: "alice"}, models.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	foundErr := false
	for _, s := range res.Sources {
		if s.Source == "keybase" && s.Status == "error" && strings.Contains(s.Note, "Invalid username") {
			foundErr = true
		}
	}
	if !foundErr {
		t.Errorf("keybase API error not reported: %+v", res.Sources)
	}

	// Disabled providers yield a note and no evidence.
	cfg := config.Default()
	cfg.Sources.Social.HackerNews = false
	cfg.Sources.Social.GitLab = false
	cfg.Sources.Social.Keybase = false
	m2, _ := New(cfg, m.client)
	res, err = m2.Collect(ctx, models.Target{Type: models.TargetUsername, Value: "alice"}, models.RunOptions{})
	if err != nil || len(res.Evidence) != 0 || len(res.Sources) != 0 || len(res.Notes) == 0 {
		t.Errorf("disabled providers result = %+v err=%v", res, err)
	}
}
