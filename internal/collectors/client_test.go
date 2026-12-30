package collectors

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type memCache struct {
	mu   sync.Mutex
	data map[string][]byte
}

func newMemCache() *memCache { return &memCache{data: map[string][]byte{}} }

func (m *memCache) Get(_ context.Context, key string) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.data[key]
	return b, ok
}

func (m *memCache) Set(_ context.Context, key string, payload []byte, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[key] = append([]byte(nil), payload...)
	return nil
}

func (m *memCache) len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.data)
}

func newTestClient(cache CacheStore) *Client {
	c := NewClient(cache, time.Hour, 5*time.Second)
	c.Limiter = NewHostLimiter(8, 0)
	return c
}

func TestClientGETUsesCacheButAuthenticatedDoesNot(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "max-age=60")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	cache := newMemCache()
	c := newTestClient(cache)
	ctx := context.Background()

	resp, err := c.Do(ctx, srv.URL+"/public", RequestOptions{Cache: true})
	if err != nil || resp.Status != 200 || resp.FromCache {
		t.Fatalf("first GET: resp=%+v err=%v", resp, err)
	}
	resp, err = c.Do(ctx, srv.URL+"/public", RequestOptions{Cache: true})
	if err != nil || !resp.FromCache || string(resp.Body) != `{"ok":true}` {
		t.Fatalf("second GET should be cached: resp=%+v err=%v", resp, err)
	}
	if hits.Load() != 1 || cache.len() != 1 {
		t.Fatalf("hits=%d cache=%d", hits.Load(), cache.len())
	}

	// Authenticated requests must bypass cache entirely.
	for i := 0; i < 2; i++ {
		_, err := c.Do(ctx, srv.URL+"/private", RequestOptions{Cache: true, Headers: map[string]string{"Authorization": "Bearer SECRET"}})
		if err != nil {
			t.Fatal(err)
		}
	}
	if hits.Load() != 3 || cache.len() != 1 {
		t.Fatalf("authenticated request used cache: hits=%d cache=%d", hits.Load(), cache.len())
	}

	// Non-2xx responses are not cached.
	srv404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv404.Close()
	for i := 0; i < 2; i++ {
		resp, err := c.Do(ctx, srv404.URL+"/missing", RequestOptions{Cache: true})
		if err != nil || resp.Status != 404 || resp.FromCache {
			t.Fatalf("404 should not cache: resp=%+v err=%v", resp, err)
		}
	}
	if cache.len() != 1 {
		t.Fatalf("404 was cached: %d", cache.len())
	}
}

func TestClientNoRedirectAndFinalURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/final", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("done"))
	}))
	defer srv.Close()
	c := newTestClient(nil)
	ctx := context.Background()

	resp, err := c.Do(ctx, srv.URL+"/start", RequestOptions{NoRedirect: true})
	if err != nil || resp.Status != http.StatusFound || resp.Header.Get("Location") != "/final" {
		t.Fatalf("NoRedirect resp=%+v err=%v", resp, err)
	}
	if !strings.HasSuffix(resp.FinalURL, "/start") {
		t.Errorf("NoRedirect FinalURL = %q", resp.FinalURL)
	}
	resp, err = c.Do(ctx, srv.URL+"/start", RequestOptions{})
	if err != nil || resp.Status != 200 || !strings.HasSuffix(resp.FinalURL, "/final") || string(resp.Body) != "done" {
		t.Fatalf("redirect follow resp=%+v err=%v", resp, err)
	}
}

func TestClientTruncatesBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("0123456789"))
	}))
	defer srv.Close()
	c := newTestClient(nil)
	resp, err := c.Do(context.Background(), srv.URL, RequestOptions{MaxBodyBytes: 5})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Truncated || string(resp.Body) != "01234" {
		t.Fatalf("truncation failed: truncated=%v body=%q", resp.Truncated, resp.Body)
	}
}

func TestDoJSONDecodesAndMapsStatusErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte(`{"name":"alice","n":2}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	c := newTestClient(nil)
	var out struct {
		Name string `json:"name"`
		N    int    `json:"n"`
	}
	_, err := c.DoJSON(context.Background(), http.MethodGet, srv.URL+"/ok", nil, nil, &out)
	if err != nil || out.Name != "alice" || out.N != 2 {
		t.Fatalf("DoJSON ok: out=%+v err=%v", out, err)
	}
	_, err = c.DoJSON(context.Background(), http.MethodGet, srv.URL+"/missing/secret-path", nil, nil, nil)
	if !IsNotFound(err) || StatusCode(err) != 404 {
		t.Fatalf("DoJSON 404 err=%v", err)
	}
	if strings.Contains(err.Error(), "secret-path") {
		t.Errorf("status error leaked path: %v", err)
	}
}

func TestClientTransportErrorDoesNotLeakQuery(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	c := NewClient(nil, time.Hour, time.Second)
	c.Limiter = NewHostLimiter(2, 0)
	_, err = c.Do(context.Background(), "http://"+addr+"/path?api_key=SUPERSECRET&email=user@example.com", RequestOptions{})
	if err == nil {
		t.Fatal("expected connection error")
	}
	if strings.Contains(err.Error(), "SUPERSECRET") || strings.Contains(err.Error(), "user@example.com") || strings.Contains(err.Error(), "/path") {
		t.Errorf("transport error leaked URL details: %v", err)
	}
	var re *RequestError
	if !errors.As(err, &re) || re.Host != "127.0.0.1" {
		t.Errorf("expected RequestError for host, got %T %v", err, err)
	}
}

func TestHostLimiterBoundsConcurrency(t *testing.T) {
	var active, maxActive atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := active.Add(1)
		for {
			prev := maxActive.Load()
			if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
		active.Add(-1)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	c := NewClient(nil, time.Hour, 5*time.Second)
	c.Limiter = NewHostLimiter(2, 0)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Do(context.Background(), srv.URL, RequestOptions{}); err != nil {
				t.Errorf("request failed: %v", err)
			}
		}()
	}
	wg.Wait()
	if maxActive.Load() > 2 {
		t.Errorf("max concurrent requests per host = %d, want <= 2", maxActive.Load())
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Limiter.Acquire(ctx, "example.invalid"); err == nil {
		t.Error("Acquire with canceled context should fail")
	}
}

func TestClientTransportDisablesKeepAlivesToAvoidIdleChannelNoise(t *testing.T) {
	c := NewClient(nil, time.Hour, time.Second)
	tr, ok := c.HTTP.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("unexpected transport type %T", c.HTTP.Transport)
	}
	if !tr.DisableKeepAlives {
		t.Error("keep-alives should be disabled so unsolicited idle-channel data cannot pollute scans")
	}
	if tr.ForceAttemptHTTP2 {
		t.Error("HTTP/2 should stay disabled for predictable legacy-site probes")
	}
}

func TestCachedResponseJSONRoundTrip(t *testing.T) {
	in := CachedResponse{Status: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte("x"), FinalURL: "https://example.com"}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out CachedResponse
	if err := json.Unmarshal(b, &out); err != nil || out.Status != 200 || string(out.Body) != "x" || out.FinalURL != in.FinalURL {
		t.Fatalf("roundtrip failed: %+v %v", out, err)
	}
}
