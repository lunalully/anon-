package collectors

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestGitHubClientMethods(t *testing.T) {
	var sawAuth, sawVersion string
	mux := http.NewServeMux()
	mux.HandleFunc("/users/alice", func(w http.ResponseWriter, r *http.Request) {
		sawAuth = r.Header.Get("Authorization")
		sawVersion = r.Header.Get("X-GitHub-Api-Version")
		_, _ = w.Write([]byte(`{"login":"alice","id":1,"name":"Alice","blog":"https://alice.example","public_repos":2}`))
	})
	mux.HandleFunc("/users/alice/repos", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("type") != "owner" || r.URL.Query().Get("per_page") != "100" {
			t.Errorf("repos query = %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`[{"id":10,"name":"repo","full_name":"alice/repo","html_url":"https://github.com/alice/repo","stargazers_count":3}]`))
	})
	mux.HandleFunc("/users/alice/orgs", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"login":"acme","id":2,"html_url":"https://github.com/acme"}]`))
	})
	mux.HandleFunc("/users/alice/events/public", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"id":"e1","type":"PushEvent","created_at":"2026-01-01T00:00:00Z","repo":{"name":"alice/repo"}}]`))
	})
	mux.HandleFunc("/search/users", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != `"Alice Example" in:name` {
			t.Errorf("search q = %q", r.URL.Query().Get("q"))
		}
		_, _ = w.Write([]byte(`{"total_count":1,"incomplete_results":false,"items":[{"login":"alice","html_url":"https://github.com/alice"}]}`))
	})
	mux.HandleFunc("/search/commits", func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Query().Get("q"), "author-email:user@example.com") {
			t.Errorf("commit q = %q", r.URL.Query().Get("q"))
		}
		_, _ = w.Write([]byte(`{"total_count":1,"incomplete_results":false,"items":[{"sha":"abcdef1234567","html_url":"https://github.com/alice/repo/commit/abcdef1","repository":{"full_name":"alice/repo","html_url":"https://github.com/alice/repo","private":false,"visibility":"public"},"author":{"login":"alice","html_url":"https://github.com/alice"},"commit":{"author":{"name":"Alice","email":"user@example.com","date":"2026-01-01T00:00:00Z"},"message":"fix: something"}}]}`))
	})
	mux.HandleFunc("/users/missing", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) })
	mux.HandleFunc("/users/limited", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(90*time.Second).Unix(), 10))
		w.WriteHeader(403)
	})
	mux.HandleFunc("/users/unauth", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	gh := NewGitHubClient(newTestClient(nil), "tok_secret", srv.URL)
	ctx := context.Background()
	u, err := gh.GetUser(ctx, "alice")
	if err != nil || u.Login != "alice" || u.Name != "Alice" || u.Blog != "https://alice.example" {
		t.Fatalf("GetUser: %+v %v", u, err)
	}
	if sawAuth != "Bearer tok_secret" || sawVersion != "2022-11-28" {
		t.Errorf("headers wrong: auth=%q version=%q", sawAuth, sawVersion)
	}
	repos, err := gh.ListRepos(ctx, "alice", 100)
	if err != nil || len(repos) != 1 || repos[0].FullName != "alice/repo" || repos[0].StargazersCount != 3 {
		t.Fatalf("ListRepos: %+v %v", repos, err)
	}
	orgs, err := gh.ListOrgs(ctx, "alice")
	if err != nil || len(orgs) != 1 || orgs[0].Login != "acme" {
		t.Fatalf("ListOrgs: %+v %v", orgs, err)
	}
	events, err := gh.ListPublicEvents(ctx, "alice")
	if err != nil || len(events) != 1 || events[0].Type != "PushEvent" {
		t.Fatalf("ListPublicEvents: %+v %v", events, err)
	}
	users, total, err := gh.SearchUsers(ctx, `"Alice Example" in:name`, 5)
	if err != nil || total != 1 || len(users) != 1 || users[0].Login != "alice" {
		t.Fatalf("SearchUsers: %+v total=%d err=%v", users, total, err)
	}
	commits, total, err := gh.SearchCommitsByEmail(ctx, "user@example.com", 5)
	if err != nil || total != 1 || len(commits) != 1 || commits[0].Author == nil || commits[0].Author.Login != "alice" || commits[0].Repository.FullName != "alice/repo" {
		t.Fatalf("SearchCommitsByEmail: %+v total=%d err=%v", commits, total, err)
	}
	if commits[0].Repository.Private || commits[0].Repository.Visibility != "public" {
		t.Errorf("repository visibility fields not decoded: %+v", commits[0].Repository)
	}

	if _, err := gh.GetUser(ctx, "missing"); !errors.Is(err, ErrGitHubNotFound) {
		t.Errorf("404 error = %v, want ErrGitHubNotFound", err)
	}
	_, err = gh.GetUser(ctx, "limited")
	var rl *GitHubRateLimitError
	if !errors.As(err, &rl) || rl.ResetAt.IsZero() || !strings.Contains(err.Error(), "rate limit") {
		t.Errorf("rate limit error = %T %v", err, err)
	}
	_, err = gh.GetUser(ctx, "unauth")
	if err == nil || !strings.Contains(err.Error(), "authentication failed") || strings.Contains(err.Error(), "tok_secret") {
		t.Errorf("401 error = %v", err)
	}
}

func TestGitHubSearchCommitsPerPageClampAndPrivateFields(t *testing.T) {
	var sawPerPage string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawPerPage = r.URL.Query().Get("per_page")
		_, _ = w.Write([]byte(`{"total_count":1,"items":[{"sha":"abc","html_url":"https://github.com/org/secret-repo/commit/abc","repository":{"full_name":"org/secret-repo","private":true,"visibility":"private"},"commit":{"author":{"name":"Alice","email":"user@example.com"},"message":"private work"}}]}`))
	}))
	defer srv.Close()
	gh := NewGitHubClient(newTestClient(nil), "tok", srv.URL)
	items, total, err := gh.SearchCommitsByEmail(context.Background(), "user@example.com", 250)
	if err != nil || total != 1 || len(items) != 1 {
		t.Fatalf("SearchCommitsByEmail: items=%+v total=%d err=%v", items, total, err)
	}
	if sawPerPage != "100" {
		t.Errorf("per_page = %q, want clamp to 100", sawPerPage)
	}
	if !items[0].Repository.Private || items[0].Repository.Visibility != "private" {
		t.Errorf("private repository metadata not decoded: %+v", items[0].Repository)
	}
}
