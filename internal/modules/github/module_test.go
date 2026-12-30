package github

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

func newGitHubTestModule(t *testing.T) (*Module, *config.Config, *httptest.Server) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/users/alice", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"login":"alice","id":1,"html_url":"https://github.com/alice","type":"User",
			"name":"Alice Example","company":"Acme","blog":"alice.example","location":"Earth",
			"email":"Alice@Example.com","bio":"Building things at https://alice.example/projects",
			"twitter_username":"alice_dev","public_repos":3,"public_gists":1,"followers":10,"following":2,
			"created_at":"2020-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"
		}`))
	})
	mux.HandleFunc("/users/alice/repos", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[
			{"id":1,"name":"forkrepo","full_name":"alice/forkrepo","html_url":"https://github.com/alice/forkrepo","fork":true,"stargazers_count":100,"forks_count":1,"language":"Go","description":"forked","homepage":"","topics":[],"pushed_at":"2026-01-01T00:00:00Z"},
			{"id":2,"name":"low","full_name":"alice/low","html_url":"https://github.com/alice/low","fork":false,"stargazers_count":1,"forks_count":0,"language":"Rust","description":"low stars","homepage":"https://low.example","topics":["cli"],"pushed_at":"2025-01-01T00:00:00Z"},
			{"id":3,"name":"high","full_name":"alice/high","html_url":"https://github.com/alice/high","fork":false,"stargazers_count":50,"forks_count":5,"language":"Go","description":"high stars","homepage":"https://high.example","topics":["osint","go"],"pushed_at":"2026-02-01T00:00:00Z"}
		]`))
	})
	mux.HandleFunc("/users/alice/orgs", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"login":"acme-org","id":9,"description":"Acme OSS","html_url":"https://github.com/acme-org"}]`))
	})
	mux.HandleFunc("/users/alice/events/public", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[
			{"id":"e1","type":"PushEvent","created_at":"2026-01-01T00:00:00Z","repo":{"name":"alice/high"}},
			{"id":"e2","type":"WatchEvent","created_at":"2026-03-01T00:00:00Z","repo":{"name":"other/repo"}}
		]`))
	})
	mux.HandleFunc("/users/missing", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) })
	mux.HandleFunc("/users/limited", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.WriteHeader(403)
	})
	srv := httptest.NewServer(mux)
	cfg := config.Default()
	cfg.Sources.GitHub.MaxRepos = 2
	client := collectors.NewClient(nil, time.Hour, 3*time.Second)
	client.Limiter = collectors.NewHostLimiter(8, 0)
	gh := collectors.NewGitHubClient(client, "tok", srv.URL)
	return NewWithClient(cfg, gh), cfg, srv
}

func TestGitHubCollectProfileReposOrgs(t *testing.T) {
	m, _, srv := newGitHubTestModule(t)
	defer srv.Close()
	res, err := m.Collect(context.Background(), models.Target{Type: models.TargetUsername, Value: "Alice", Origin: models.OriginPrimary}, models.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Evidence) != 4 {
		t.Fatalf("evidence = %d: %+v", len(res.Evidence), res.Evidence)
	}
	profile := res.Evidence[0]
	if profile.Kind != "profile" || profile.Value != "alice" || profile.Confidence != models.ConfidenceHigh {
		t.Errorf("profile evidence = %+v", profile)
	}
	if profile.Attributes.DisplayName != "Alice Example" || profile.Attributes.PublicEmail != "alice@example.com" ||
		profile.Attributes.Location != "Earth" || profile.Attributes.Company != "Acme" || profile.Attributes.Verification != "api" {
		t.Errorf("profile attrs = %+v", profile.Attributes)
	}
	if profile.Snippet != "Building things at https://alice.example/projects" {
		t.Errorf("profile snippet = %q", profile.Snippet)
	}
	if !strings.HasPrefix(profile.Attributes.Website, "https://alice.example") {
		t.Errorf("website = %q", profile.Attributes.Website)
	}
	links := strings.Join(profile.Attributes.Links, " ")
	for _, want := range []string{"https://alice.example", "https://alice.example/projects", "https://twitter.com/alice_dev"} {
		if !strings.Contains(links, want) {
			t.Errorf("profile links missing %q: %v", want, profile.Attributes.Links)
		}
	}
	if profile.Metadata["followers"] != "10" || profile.Metadata["public_repos"] != "3" || profile.Metadata["twitter_username"] != "alice_dev" {
		t.Errorf("profile metadata = %v", profile.Metadata)
	}
	// Repos: fork filtered, sorted by stars desc, capped at 2.
	if res.Evidence[1].Kind != "repository" || res.Evidence[1].Value != "alice/high" || res.Evidence[2].Value != "alice/low" {
		t.Errorf("repo ordering/filtering wrong: %s, %s", res.Evidence[1].Value, res.Evidence[2].Value)
	}
	if res.Evidence[1].Metadata["stars"] != "50" || res.Evidence[1].Metadata["language"] != "Go" || res.Evidence[1].Metadata["topics"] != "osint, go" {
		t.Errorf("repo metadata = %v", res.Evidence[1].Metadata)
	}
	if res.Evidence[1].Attributes.Website != "https://high.example" {
		t.Errorf("repo homepage = %q", res.Evidence[1].Attributes.Website)
	}
	if res.Evidence[3].Kind != "organization" || res.Evidence[3].Value != "acme-org" || res.Evidence[3].Snippet != "Acme OSS" {
		t.Errorf("org evidence = %+v", res.Evidence[3])
	}
	srcs := map[string]string{}
	for _, s := range res.Sources {
		srcs[s.Source] = s.Status
	}
	if srcs["github:profile"] != "ok" || srcs["github:repositories"] != "ok" || srcs["github:organizations"] != "ok" {
		t.Errorf("sources = %v", srcs)
	}
	if _, ok := srcs["github:events"]; ok {
		t.Error("non-deep run should not fetch events")
	}
}

func TestGitHubCollectDeepAndIncludeForks(t *testing.T) {
	m, cfg, srv := newGitHubTestModule(t)
	defer srv.Close()
	cfg.Sources.GitHub.IncludeForks = true
	cfg.Sources.GitHub.MaxRepos = 3
	res, err := m.Collect(context.Background(), models.Target{Type: models.TargetUsername, Value: "alice"}, models.RunOptions{Deep: true})
	if err != nil {
		t.Fatal(err)
	}
	var repoVals, kinds []string
	var activity *models.Evidence
	for i := range res.Evidence {
		e := &res.Evidence[i]
		kinds = append(kinds, e.Kind)
		if e.Kind == "repository" {
			repoVals = append(repoVals, e.Value)
		}
		if e.Kind == "activity" {
			activity = e
		}
	}
	if len(repoVals) != 3 || repoVals[0] != "alice/forkrepo" || repoVals[1] != "alice/high" {
		t.Errorf("fork inclusion/sorting wrong: %v", repoVals)
	}
	if activity == nil || !strings.Contains(activity.Snippet, "WatchEvent") || !strings.Contains(activity.Snippet, "2026-03-01") || activity.Metadata["event_count"] != "2" {
		t.Errorf("activity evidence = %+v", activity)
	}
	foundEvents := false
	for _, s := range res.Sources {
		if s.Source == "github:events" && s.Status == "ok" && s.Results == 1 {
			foundEvents = true
		}
	}
	if !foundEvents {
		t.Errorf("deep run missing events source: %+v", res.Sources)
	}
}

func TestGitHubNotFoundAndRateLimit(t *testing.T) {
	m, _, srv := newGitHubTestModule(t)
	defer srv.Close()
	ctx := context.Background()
	res, err := m.Collect(ctx, models.Target{Type: models.TargetUsername, Value: "missing"}, models.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Evidence) != 0 || len(res.Sources) != 1 || res.Sources[0].Status != "not_found" {
		t.Errorf("not-found result = %+v", res)
	}
	res, err = m.Collect(ctx, models.Target{Type: models.TargetUsername, Value: "limited"}, models.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Sources) != 1 || res.Sources[0].Status != "rate_limited" || !strings.Contains(res.Sources[0].Note, "rate limit") {
		t.Errorf("rate limit result = %+v", res.Sources)
	}
	if _, err := m.Collect(ctx, models.Target{Type: models.TargetEmail, Value: "a@b.com"}, models.RunOptions{}); err == nil {
		t.Error("expected target type error")
	}
	// Configured GitHub module disable is reflected in Info.
	if !m.Info().Enabled {
		t.Error("module should be enabled")
	}
}
