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

	"github.com/lunalully/anon-/internal/parser"
	"github.com/lunalully/anon-/pkg/helpers"
)

// SearchResult is one normalized public web/HN result.
type SearchResult struct {
	Provider    string            `json:"provider"`
	Title       string            `json:"title"`
	URL         string            `json:"url"`
	Snippet     string            `json:"snippet,omitempty"`
	PublishedAt time.Time         `json:"published_at,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
}

// Searcher is a pluggable search API provider.
type Searcher interface {
	Name() string
	Search(ctx context.Context, query string, limit int) ([]SearchResult, error)
}

func clampLimit(limit, def, max int) int {
	if limit <= 0 {
		return def
	}
	if limit > max {
		return max
	}
	return limit
}

func mapSearchHTTPError(provider string, resp *Response, err error) error {
	var se *HTTPStatusError
	if !errors.As(err, &se) {
		return err
	}
	status := se.StatusCode
	if resp != nil {
		status = resp.Status
	}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("%s API authentication/authorization failed (HTTP %d); check the configured API key", provider, status)
	case http.StatusTooManyRequests:
		return fmt.Errorf("%s API rate limit reached (HTTP 429)", provider)
	case http.StatusPaymentRequired:
		return fmt.Errorf("%s API quota or plan exhausted (HTTP 402)", provider)
	default:
		return fmt.Errorf("%s API returned HTTP %d", provider, status)
	}
}

// DuckDuckGoSearcher uses the public DuckDuckGo Instant Answer API. It is not
// a full web index and often returns few or no results for personal names.
type DuckDuckGoSearcher struct {
	Client   *Client
	Endpoint string
}

func NewDuckDuckGoSearcher(c *Client) *DuckDuckGoSearcher {
	return &DuckDuckGoSearcher{Client: c, Endpoint: "https://api.duckduckgo.com/"}
}

func (d *DuckDuckGoSearcher) Name() string { return "duckduckgo" }

func (d *DuckDuckGoSearcher) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	limit = clampLimit(limit, 10, 30)
	q := url.Values{}
	q.Set("q", query)
	q.Set("format", "json")
	q.Set("no_html", "1")
	q.Set("skip_disambig", "1")
	q.Set("t", "anon")
	u := strings.TrimRight(d.Endpoint, "/") + "/?" + q.Encode()
	var payload struct {
		Heading        string `json:"Heading"`
		AbstractText   string `json:"AbstractText"`
		AbstractURL    string `json:"AbstractURL"`
		AbstractSource string `json:"AbstractSource"`
		Results        []struct {
			FirstURL string `json:"FirstURL"`
			Text     string `json:"Text"`
		} `json:"Results"`
		RelatedTopics []ddgTopic `json:"RelatedTopics"`
	}
	resp, err := d.Client.Do(ctx, u, RequestOptions{Cache: true})
	if err != nil {
		return nil, err
	}
	if resp.Status < 200 || resp.Status >= 300 {
		return nil, mapSearchHTTPError("DuckDuckGo", resp, &HTTPStatusError{StatusCode: resp.Status})
	}
	if err := jsonUnmarshalBytes(resp.Body, &payload); err != nil {
		return nil, fmt.Errorf("DuckDuckGo returned an unreadable response: %w", err)
	}
	var out []SearchResult
	add := func(title, rawURL, snippet, source string) {
		abs, ok := helpers.AbsoluteHTTPURL(rawURL)
		if !ok {
			return
		}
		title = strings.TrimSpace(parser.StripHTML(title))
		if title == "" {
			title = helpers.Truncate(snippet, 80)
		}
		if title == "" {
			return
		}
		out = append(out, SearchResult{
			Provider: "duckduckgo", Title: title, URL: abs,
			Snippet:  helpers.Truncate(parser.StripHTML(snippet), 400),
			Metadata: map[string]string{"kind": source, "source": payload.AbstractSource},
		})
	}
	if payload.AbstractURL != "" {
		add(payload.Heading, payload.AbstractURL, payload.AbstractText, "instant_answer")
	}
	for _, r := range payload.Results {
		add(r.Text, r.FirstURL, r.Text, "result")
	}
	var walk func(topics []ddgTopic)
	walk = func(topics []ddgTopic) {
		for _, t := range topics {
			if t.FirstURL != "" {
				add(t.Text, t.FirstURL, t.Text, "related_topic")
			}
			if len(t.Topics) > 0 {
				walk(t.Topics)
			}
		}
	}
	walk(payload.RelatedTopics)
	return dedupeSearchResults(out, limit), nil
}

type ddgTopic struct {
	FirstURL string     `json:"FirstURL"`
	Text     string     `json:"Text"`
	Topics   []ddgTopic `json:"Topics"`
}

// BraveSearcher uses the Brave Search API (requires a subscription token).
type BraveSearcher struct {
	Client   *Client
	APIKey   string
	Endpoint string
}

func NewBraveSearcher(c *Client, apiKey string) *BraveSearcher {
	return &BraveSearcher{Client: c, APIKey: strings.TrimSpace(apiKey), Endpoint: "https://api.search.brave.com/res/v1/web/search"}
}

func (b *BraveSearcher) Name() string { return "brave" }

func (b *BraveSearcher) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	if b.APIKey == "" {
		return nil, errors.New("brave: API key not configured")
	}
	limit = clampLimit(limit, 10, 20)
	q := url.Values{}
	q.Set("q", query)
	q.Set("count", strconv.Itoa(limit))
	q.Set("safesearch", "moderate")
	u := b.Endpoint + "?" + q.Encode()
	headers := map[string]string{"Accept": "application/json", "X-Subscription-Token": b.APIKey}
	resp, err := b.Client.Do(ctx, u, RequestOptions{Headers: headers, Cache: true})
	if err != nil {
		return nil, err
	}
	if resp.Status < 200 || resp.Status >= 300 {
		return nil, mapSearchHTTPError("Brave Search", resp, &HTTPStatusError{StatusCode: resp.Status})
	}
	var payload struct {
		Web struct {
			Results []struct {
				Title       string `json:"title"`
				URL         string `json:"url"`
				Description string `json:"description"`
				Age         string `json:"age"`
				PageAge     string `json:"page_age"`
				Profile     struct {
					Name string `json:"name"`
				} `json:"profile"`
			} `json:"results"`
		} `json:"web"`
	}
	if err := jsonUnmarshalBytes(resp.Body, &payload); err != nil {
		return nil, fmt.Errorf("Brave Search returned an unreadable response: %w", err)
	}
	out := make([]SearchResult, 0, len(payload.Web.Results))
	for _, r := range payload.Web.Results {
		abs, ok := helpers.AbsoluteHTTPURL(r.URL)
		if !ok {
			continue
		}
		meta := map[string]string{}
		if r.Age != "" {
			meta["age"] = r.Age
		}
		if r.Profile.Name != "" {
			meta["profile"] = r.Profile.Name
		}
		out = append(out, SearchResult{
			Provider: "brave", Title: parser.StripHTML(r.Title), URL: abs,
			Snippet: helpers.Truncate(parser.StripHTML(r.Description), 400), Metadata: meta,
		})
	}
	return dedupeSearchResults(out, limit), nil
}

// SerperSearcher uses the Serper.dev search API (requires an API key).
type SerperSearcher struct {
	Client   *Client
	APIKey   string
	Endpoint string
}

func NewSerperSearcher(c *Client, apiKey string) *SerperSearcher {
	return &SerperSearcher{Client: c, APIKey: strings.TrimSpace(apiKey), Endpoint: "https://google.serper.dev/search"}
}

func (s *SerperSearcher) Name() string { return "serper" }

func (s *SerperSearcher) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	if s.APIKey == "" {
		return nil, errors.New("serper: API key not configured")
	}
	limit = clampLimit(limit, 10, 100)
	payload := map[string]any{"q": query, "num": limit}
	headers := map[string]string{"X-API-KEY": s.APIKey, "Accept": "application/json"}
	resp, err := s.Client.DoJSON(ctx, http.MethodPost, s.Endpoint, headers, payload, nil)
	if err != nil {
		var se *HTTPStatusError
		if errors.As(err, &se) {
			return nil, mapSearchHTTPError("Serper", resp, err)
		}
		return nil, err
	}
	var decoded struct {
		Organic []struct {
			Title   string `json:"title"`
			Link    string `json:"link"`
			Snippet string `json:"snippet"`
			Date    string `json:"date"`
		} `json:"organic"`
	}
	if err := jsonUnmarshalBytes(resp.Body, &decoded); err != nil {
		return nil, fmt.Errorf("Serper returned an unreadable response: %w", err)
	}
	out := make([]SearchResult, 0, len(decoded.Organic))
	for _, r := range decoded.Organic {
		abs, ok := helpers.AbsoluteHTTPURL(r.Link)
		if !ok {
			continue
		}
		meta := map[string]string{}
		if r.Date != "" {
			meta["date"] = r.Date
		}
		out = append(out, SearchResult{
			Provider: "serper", Title: parser.StripHTML(r.Title), URL: abs,
			Snippet: helpers.Truncate(parser.StripHTML(r.Snippet), 400), Metadata: meta,
		})
	}
	return dedupeSearchResults(out, limit), nil
}

// SearxngSearcher queries an operator-supplied SearXNG instance's JSON API.
type SearxngSearcher struct {
	Client  *Client
	BaseURL string
}

func NewSearxngSearcher(c *Client, baseURL string) *SearxngSearcher {
	return &SearxngSearcher{Client: c, BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/")}
}

func (s *SearxngSearcher) Name() string { return "searxng" }

func (s *SearxngSearcher) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	if s.BaseURL == "" {
		return nil, errors.New("searxng: instance URL not configured")
	}
	limit = clampLimit(limit, 10, 30)
	q := url.Values{}
	q.Set("q", query)
	q.Set("format", "json")
	u := s.BaseURL + "/search?" + q.Encode()
	resp, err := s.Client.Do(ctx, u, RequestOptions{Cache: true})
	if err != nil {
		return nil, err
	}
	if resp.Status < 200 || resp.Status >= 300 {
		return nil, mapSearchHTTPError("SearXNG", resp, &HTTPStatusError{StatusCode: resp.Status})
	}
	var payload struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
			Engine  string `json:"engine"`
		} `json:"results"`
	}
	if err := jsonUnmarshalBytes(resp.Body, &payload); err != nil {
		return nil, fmt.Errorf("SearXNG instance did not return JSON (enable the json format in SearXNG): %w", err)
	}
	out := make([]SearchResult, 0, len(payload.Results))
	for _, r := range payload.Results {
		abs, ok := helpers.AbsoluteHTTPURL(r.URL)
		if !ok {
			continue
		}
		out = append(out, SearchResult{
			Provider: "searxng", Title: parser.StripHTML(r.Title), URL: abs,
			Snippet:  helpers.Truncate(parser.StripHTML(r.Content), 400),
			Metadata: map[string]string{"engine": r.Engine},
		})
	}
	return dedupeSearchResults(out, limit), nil
}

// HackerNewsSearcher uses the public Algolia Hacker News Search API to find
// public stories and comments mentioning a query.
type HackerNewsSearcher struct {
	Client   *Client
	Endpoint string
}

func NewHackerNewsSearcher(c *Client) *HackerNewsSearcher {
	return &HackerNewsSearcher{Client: c, Endpoint: "https://hn.algolia.com/api/v1/search"}
}

func (h *HackerNewsSearcher) Name() string { return "hackernews" }

func (h *HackerNewsSearcher) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	limit = clampLimit(limit, 10, 30)
	q := url.Values{}
	q.Set("query", query)
	q.Set("hitsPerPage", strconv.Itoa(limit))
	q.Set("tags", "(story,comment)")
	sep := "?"
	if strings.Contains(h.Endpoint, "?") {
		sep = "&"
	}
	u := h.Endpoint + sep + q.Encode()
	var payload struct {
		Hits []struct {
			ObjectID    string   `json:"objectID"`
			Title       string   `json:"title"`
			StoryTitle  string   `json:"story_title"`
			URL         string   `json:"url"`
			StoryURL    string   `json:"story_url"`
			CommentText string   `json:"comment_text"`
			Author      string   `json:"author"`
			CreatedAt   string   `json:"created_at"`
			Tags        []string `json:"_tags"`
		} `json:"hits"`
	}
	if _, err := h.Client.DoJSON(ctx, http.MethodGet, u, nil, nil, &payload); err != nil {
		var se *HTTPStatusError
		if errors.As(err, &se) {
			return nil, mapSearchHTTPError("Hacker News Algolia", nil, err)
		}
		return nil, err
	}
	out := make([]SearchResult, 0, len(payload.Hits))
	for _, hit := range payload.Hits {
		itemURL := "https://news.ycombinator.com/item?id=" + url.QueryEscape(hit.ObjectID)
		title := hit.Title
		link := hit.URL
		isComment := hit.CommentText != "" && hit.Title == ""
		if isComment || title == "" {
			if hit.StoryTitle != "" {
				title = "HN comment on: " + hit.StoryTitle
			} else {
				title = "Hacker News comment"
			}
			link = itemURL
		}
		if link == "" {
			link = itemURL
		}
		abs, ok := helpers.AbsoluteHTTPURL(link)
		if !ok {
			abs = itemURL
		}
		snippet := hit.CommentText
		if snippet == "" {
			snippet = hit.StoryTitle
		}
		meta := map[string]string{"hn_item": itemURL, "author": hit.Author}
		tr := SearchResult{
			Provider: "hackernews", Title: helpers.Truncate(parser.StripHTML(title), 160), URL: abs,
			Snippet: helpers.Truncate(parser.StripHTML(snippet), 400), Metadata: meta,
		}
		if t, err := time.Parse(time.RFC3339, hit.CreatedAt); err == nil {
			tr.PublishedAt = t
		}
		out = append(out, tr)
	}
	return dedupeSearchResults(out, limit), nil
}

func jsonUnmarshalBytes(body []byte, out any) error {
	return json.Unmarshal(body, out)
}

func dedupeSearchResults(in []SearchResult, limit int) []SearchResult {
	seen := map[string]struct{}{}
	out := make([]SearchResult, 0, len(in))
	for _, r := range in {
		key := strings.ToLower(strings.TrimRight(r.URL, "/"))
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, r)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}
