package collectors

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDuckDuckGoSearcher(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query().Get("q")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"Heading":"Luna Example",
			"AbstractText":"A public example person",
			"AbstractURL":"https://example.com/luna",
			"AbstractSource":"Example",
			"Results":[{"FirstURL":"https://example.com/result","Text":"<b>Result</b> one"}],
			"RelatedTopics":[
				{"FirstURL":"https://example.com/topic","Text":"Topic one"},
				{"Name":"Group","Topics":[{"FirstURL":"https://example.com/nested","Text":"Nested topic"}]}
			]
		}`))
	}))
	defer srv.Close()
	s := NewDuckDuckGoSearcher(newTestClient(nil))
	s.Endpoint = srv.URL
	res, err := s.Search(context.Background(), `"Luna Example"`, 10)
	if err != nil {
		t.Fatal(err)
	}
	if gotQuery != `"Luna Example"` {
		t.Errorf("query = %q", gotQuery)
	}
	if len(res) != 4 {
		t.Fatalf("results = %d: %+v", len(res), res)
	}
	if res[0].Provider != "duckduckgo" || res[0].URL != "https://example.com/luna" || res[0].Title != "Luna Example" {
		t.Errorf("first result = %+v", res[0])
	}
	if !strings.Contains(res[1].Title, "Result one") {
		t.Errorf("HTML not stripped from title: %q", res[1].Title)
	}
	limited, err := s.Search(context.Background(), "x", 2)
	if err != nil || len(limited) != 2 {
		t.Errorf("limit not applied: %d %v", len(limited), err)
	}
}

func TestBraveSearcher(t *testing.T) {
	var sawToken, sawQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawToken = r.Header.Get("X-Subscription-Token")
		sawQuery = r.URL.Query().Get("q")
		if r.URL.Query().Get("count") != "3" {
			t.Errorf("count param = %q", r.URL.Query().Get("count"))
		}
		_, _ = w.Write([]byte(`{"web":{"results":[
			{"title":"One","url":"https://one.example/a","description":"First <strong>hit</strong>","age":"1 day ago"},
			{"title":"Two","url":"https://two.example/b","description":"Second hit"}
		]}}`))
	}))
	defer srv.Close()
	s := NewBraveSearcher(newTestClient(nil), "brave-secret")
	s.Endpoint = srv.URL
	res, err := s.Search(context.Background(), "luna", 3)
	if err != nil {
		t.Fatal(err)
	}
	if sawToken != "brave-secret" || sawQuery != "luna" {
		t.Errorf("request headers/query wrong: token=%q query=%q", sawToken, sawQuery)
	}
	if len(res) != 2 || res[0].Provider != "brave" || res[0].Snippet != "First hit" || res[0].Metadata["age"] != "1 day ago" {
		t.Errorf("results = %+v", res)
	}
	if _, err := NewBraveSearcher(newTestClient(nil), "").Search(context.Background(), "x", 1); err == nil {
		t.Error("expected missing key error")
	}
}

func TestSerperSearcher(t *testing.T) {
	var sawKey, sawMethod string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawKey = r.Header.Get("X-API-KEY")
		sawMethod = r.Method
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = w.Write([]byte(`{"organic":[{"title":"Serper hit","link":"https://serper.example/page","snippet":"Snippet text","date":"Jan 1"}]}`))
	}))
	defer srv.Close()
	s := NewSerperSearcher(newTestClient(nil), "serper-secret")
	s.Endpoint = srv.URL
	res, err := s.Search(context.Background(), "luna", 4)
	if err != nil {
		t.Fatal(err)
	}
	if sawKey != "serper-secret" || sawMethod != http.MethodPost || body["q"] != "luna" || body["num"].(float64) != 4 {
		t.Errorf("request wrong: key=%q method=%q body=%v", sawKey, sawMethod, body)
	}
	if len(res) != 1 || res[0].Provider != "serper" || res[0].URL != "https://serper.example/page" {
		t.Errorf("results = %+v", res)
	}
	if _, err := NewSerperSearcher(newTestClient(nil), "").Search(context.Background(), "x", 1); err == nil {
		t.Error("expected missing key error")
	}
}

func TestSearxngSearcher(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" || r.URL.Query().Get("format") != "json" {
			t.Errorf("unexpected request %s", r.URL.String())
		}
		_, _ = w.Write([]byte(`{"results":[{"title":"SX","url":"https://sx.example/x","content":"SearXNG <b>snippet</b>","engine":"duckduckgo"}]}`))
	}))
	defer srv.Close()
	s := NewSearxngSearcher(newTestClient(nil), srv.URL)
	res, err := s.Search(context.Background(), "luna", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].Provider != "searxng" || res[0].Snippet != "SearXNG snippet" || res[0].Metadata["engine"] != "duckduckgo" {
		t.Errorf("results = %+v", res)
	}
	htmlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html>not json</html>`))
	}))
	defer htmlSrv.Close()
	_, err = NewSearxngSearcher(newTestClient(nil), htmlSrv.URL).Search(context.Background(), "luna", 5)
	if err == nil || !strings.Contains(err.Error(), "did not return JSON") {
		t.Errorf("expected HTML-format error, got %v", err)
	}
}

func TestHackerNewsSearcher(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("query") != "luna" {
			t.Errorf("query = %q", r.URL.Query().Get("query"))
		}
		_, _ = w.Write([]byte(`{"hits":[
			{"objectID":"1","title":"Story about Luna","url":"https://news.example/story","story_title":"","comment_text":null,"author":"alice","created_at":"2026-01-02T03:04:05Z","_tags":["story"]},
			{"objectID":"2","title":null,"story_title":"Another story","url":null,"comment_text":"A <i>comment</i> mentioning Luna","author":"bob","created_at":"2026-02-02T03:04:05Z","_tags":["comment"]}
		]}`))
	}))
	defer srv.Close()
	s := NewHackerNewsSearcher(newTestClient(nil))
	s.Endpoint = srv.URL
	res, err := s.Search(context.Background(), "luna", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 {
		t.Fatalf("results = %d", len(res))
	}
	if res[0].URL != "https://news.example/story" || res[0].PublishedAt.IsZero() {
		t.Errorf("story result = %+v", res[0])
	}
	if res[1].URL != "https://news.ycombinator.com/item?id=2" || !strings.Contains(res[1].Title, "Another story") || res[1].Snippet != "A comment mentioning Luna" {
		t.Errorf("comment result = %+v", res[1])
	}
}

func TestSearchHTTPErrorMapping(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("X-Subscription-Token") {
		case "bad":
			w.WriteHeader(http.StatusUnauthorized)
		case "limited":
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	c := newTestClient(nil)
	for key, want := range map[string]string{"bad": "authentication/authorization", "limited": "rate limit", "err": "HTTP 500"} {
		s := NewBraveSearcher(c, key)
		s.Endpoint = srv.URL
		_, err := s.Search(context.Background(), "x", 1)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("key %q: err = %v, want substring %q", key, err, want)
		}
		if err != nil && strings.Contains(err.Error(), key) && key != "err" {
			t.Errorf("error leaked API key: %v", err)
		}
	}
}
