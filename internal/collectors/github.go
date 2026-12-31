package collectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const defaultGitHubAPI = "https://api.github.com"

// ErrGitHubNotFound indicates that the requested GitHub user/resource does
// not exist (or is not public).
var ErrGitHubNotFound = errors.New("github: not found")

// GitHubRateLimitError reports an exhausted or throttled GitHub API limit.
type GitHubRateLimitError struct {
	StatusCode int
	ResetAt    time.Time
	Message    string
}

func (e *GitHubRateLimitError) Error() string {
	if !e.ResetAt.IsZero() {
		return fmt.Sprintf("GitHub API rate limit exceeded (HTTP %d; resets around %s UTC)", e.StatusCode, e.ResetAt.UTC().Format("15:04:05"))
	}
	return fmt.Sprintf("GitHub API rate limit exceeded (HTTP %d)", e.StatusCode)
}

// GitHubUser is the public subset of GitHub's user object.
type GitHubUser struct {
	Login           string `json:"login"`
	ID              int64  `json:"id"`
	AvatarURL       string `json:"avatar_url"`
	HTMLURL         string `json:"html_url"`
	Type            string `json:"type"`
	Name            string `json:"name"`
	Company         string `json:"company"`
	Blog            string `json:"blog"`
	Location        string `json:"location"`
	Email           string `json:"email"`
	Bio             string `json:"bio"`
	TwitterUsername string `json:"twitter_username"`
	PublicRepos     int    `json:"public_repos"`
	PublicGists     int    `json:"public_gists"`
	Followers       int    `json:"followers"`
	Following       int    `json:"following"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

// GitHubRepo is the public subset of GitHub's repository object.
type GitHubRepo struct {
	ID              int64    `json:"id"`
	Name            string   `json:"name"`
	FullName        string   `json:"full_name"`
	HTMLURL         string   `json:"html_url"`
	Description     string   `json:"description"`
	Fork            bool     `json:"fork"`
	Archived        bool     `json:"archived"`
	Homepage        string   `json:"homepage"`
	Language        string   `json:"language"`
	StargazersCount int      `json:"stargazers_count"`
	ForksCount      int      `json:"forks_count"`
	Topics          []string `json:"topics"`
	CreatedAt       string   `json:"created_at"`
	UpdatedAt       string   `json:"updated_at"`
	PushedAt        string   `json:"pushed_at"`
}

// GitHubOrg is the public subset of GitHub's organization object.
type GitHubOrg struct {
	Login       string `json:"login"`
	ID          int64  `json:"id"`
	Description string `json:"description"`
	HTMLURL     string `json:"html_url"`
}

// GitHubEvent is the public subset of a GitHub event.
type GitHubEvent struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	CreatedAt string `json:"created_at"`
	Repo      struct {
		Name string `json:"name"`
	} `json:"repo"`
}

// GitHubCommitItem is one result from the commit search API.
type GitHubCommitItem struct {
	SHA        string `json:"sha"`
	HTMLURL    string `json:"html_url"`
	Repository struct {
		FullName   string `json:"full_name"`
		HTMLURL    string `json:"html_url"`
		Private    bool   `json:"private"`
		Visibility string `json:"visibility"`
	} `json:"repository"`
	Author *struct {
		Login   string `json:"login"`
		HTMLURL string `json:"html_url"`
	} `json:"author"`
	Commit struct {
		Author struct {
			Name  string `json:"name"`
			Email string `json:"email"`
			Date  string `json:"date"`
		} `json:"author"`
		Message string `json:"message"`
	} `json:"commit"`
}

type githubSearchUsers struct {
	TotalCount        int          `json:"total_count"`
	IncompleteResults bool         `json:"incomplete_results"`
	Items             []GitHubUser `json:"items"`
}

type githubSearchCommits struct {
	TotalCount        int                `json:"total_count"`
	IncompleteResults bool               `json:"incomplete_results"`
	Items             []GitHubCommitItem `json:"items"`
}

// GitHubClient is a thin, rate-limit-aware client for the official GitHub
// REST API. Supplying a token raises limits and enables higher search quotas;
// it is only placed in the Authorization header and is never logged or cached.
type GitHubClient struct {
	Client  *Client
	BaseURL string
	Token   string
}

// NewGitHubClient constructs a client. baseURL may be empty for api.github.com.
func NewGitHubClient(c *Client, token, baseURL string) *GitHubClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = defaultGitHubAPI
	}
	if c == nil {
		c = NewClient(nil, 0, 0)
	}
	return &GitHubClient{Client: c, BaseURL: strings.TrimRight(baseURL, "/"), Token: strings.TrimSpace(token)}
}

func (g *GitHubClient) headers(accept string) map[string]string {
	h := map[string]string{
		"Accept":               accept,
		"X-GitHub-Api-Version": "2022-11-28",
	}
	if g.Token != "" {
		h["Authorization"] = "Bearer " + g.Token
	}
	return h
}

func (g *GitHubClient) wrapError(resp *Response, err error) error {
	if err == nil {
		return nil
	}
	var se *HTTPStatusError
	if !errors.As(err, &se) {
		return err
	}
	status := se.StatusCode
	if resp != nil {
		status = resp.Status
	}
	switch {
	case status == http.StatusNotFound || status == http.StatusGone:
		return ErrGitHubNotFound
	case status == http.StatusUnauthorized:
		return errors.New("GitHub API authentication failed (HTTP 401); check api_keys.github / GITHUB_TOKEN")
	case status == http.StatusForbidden || status == http.StatusTooManyRequests:
		rl := &GitHubRateLimitError{StatusCode: status}
		if resp != nil {
			if resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "" || status == http.StatusTooManyRequests {
				if reset := resp.Header.Get("X-RateLimit-Reset"); reset != "" {
					if sec, e := strconv.ParseInt(reset, 10, 64); e == nil {
						rl.ResetAt = time.Unix(sec, 0)
					}
				}
				return rl
			}
		}
		return fmt.Errorf("GitHub API refused the request (HTTP %d)", status)
	case status == http.StatusUnprocessableEntity:
		return errors.New("GitHub API rejected the search query (HTTP 422)")
	default:
		return fmt.Errorf("GitHub API returned HTTP %d", status)
	}
}

// doGet performs a GET, decodes 2xx JSON, and maps errors consistently.
func (g *GitHubClient) doGet(ctx context.Context, path, accept string, out any) error {
	resp, err := g.Client.Do(ctx, g.BaseURL+path, RequestOptions{
		Method:  http.MethodGet,
		Headers: g.headers(accept),
		Cache:   true,
	})
	if err != nil {
		return err
	}
	if resp.Status < 200 || resp.Status >= 300 {
		return g.wrapError(resp, &HTTPStatusError{StatusCode: resp.Status, Method: http.MethodGet, Host: helpersHost(g.BaseURL)})
	}
	if out != nil {
		if err := json.Unmarshal(resp.Body, out); err != nil {
			return fmt.Errorf("decode GitHub response: %w", err)
		}
	}
	return nil
}

func helpersHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "api.github.com"
	}
	return u.Host
}

// GetUser fetches a public GitHub profile.
func (g *GitHubClient) GetUser(ctx context.Context, login string) (*GitHubUser, error) {
	login = strings.TrimSpace(login)
	if login == "" {
		return nil, errors.New("empty GitHub login")
	}
	var u GitHubUser
	if err := g.doGet(ctx, "/users/"+url.PathEscape(login), "application/vnd.github+json", &u); err != nil {
		return nil, err
	}
	return &u, nil
}

// ListRepos lists one page (up to 100) of repositories owned by login.
func (g *GitHubClient) ListRepos(ctx context.Context, login string, perPage int) ([]GitHubRepo, error) {
	if perPage <= 0 || perPage > 100 {
		perPage = 100
	}
	var repos []GitHubRepo
	path := fmt.Sprintf("/users/%s/repos?type=owner&sort=updated&per_page=%d", url.PathEscape(login), perPage)
	if err := g.doGet(ctx, path, "application/vnd.github+json", &repos); err != nil {
		return nil, err
	}
	return repos, nil
}

// ListOrgs lists public organization memberships (up to 100).
func (g *GitHubClient) ListOrgs(ctx context.Context, login string) ([]GitHubOrg, error) {
	var orgs []GitHubOrg
	path := fmt.Sprintf("/users/%s/orgs?per_page=100", url.PathEscape(login))
	if err := g.doGet(ctx, path, "application/vnd.github+json", &orgs); err != nil {
		return nil, err
	}
	return orgs, nil
}

// ListPublicEvents lists recent public events (up to 30) for login.
func (g *GitHubClient) ListPublicEvents(ctx context.Context, login string) ([]GitHubEvent, error) {
	var events []GitHubEvent
	path := fmt.Sprintf("/users/%s/events/public?per_page=30", url.PathEscape(login))
	if err := g.doGet(ctx, path, "application/vnd.github+json", &events); err != nil {
		return nil, err
	}
	return events, nil
}

// SearchUsers searches GitHub users. query uses GitHub search qualifiers and
// must already include any desired "in:name" style qualifier.
func (g *GitHubClient) SearchUsers(ctx context.Context, query string, perPage int) ([]GitHubUser, int, error) {
	if perPage <= 0 || perPage > 50 {
		perPage = 10
	}
	var res githubSearchUsers
	path := fmt.Sprintf("/search/users?q=%s&per_page=%d", url.QueryEscape(query), perPage)
	if err := g.doGet(ctx, path, "application/vnd.github+json", &res); err != nil {
		return nil, 0, err
	}
	return res.Items, res.TotalCount, nil
}

// SearchCommitsByEmail searches commits whose author email matches. When a
// token is configured, GitHub's search API may also return commits from private
// or internal repositories visible to that token. Callers must enforce a
// public-only policy using Repository.Private and Repository.Visibility before
// emitting evidence.
func (g *GitHubClient) SearchCommitsByEmail(ctx context.Context, email string, perPage int) ([]GitHubCommitItem, int, error) {
	if perPage <= 0 {
		perPage = 10
	}
	if perPage > 100 {
		perPage = 100
	}
	var res githubSearchCommits
	q := url.QueryEscape("author-email:" + email)
	path := fmt.Sprintf("/search/commits?q=%s&sort=author-date&order=desc&per_page=%d", q, perPage)
	if err := g.doGet(ctx, path, "application/vnd.github+json", &res); err != nil {
		return nil, 0, err
	}
	return res.Items, res.TotalCount, nil
}
