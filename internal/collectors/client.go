// Package collectors contains the shared HTTP transport, caching adapter,
// rate limiting and API clients used by ANON collection modules.
package collectors

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/lunalully/anon-/pkg/helpers"
)

const (
	// DefaultUserAgent identifies ANON honestly to every source. ANON does not
	// impersonate browsers or attempt to evade bot protections.
	DefaultUserAgent = "ANON/1.0.7 (+https://github.com/lunalully/anon-; public-source OSINT)"
	// DefaultTimeout is used when no timeout is configured.
	DefaultTimeout = 20 * time.Second
	// DefaultMaxBodyBytes bounds memory use for any single response.
	DefaultMaxBodyBytes int64 = 1 << 20
)

// CacheStore is the minimal persistence contract used by the HTTP client.
// It stores serialized CachedResponse values with a TTL.
type CacheStore interface {
	Get(ctx context.Context, key string) (payload []byte, ok bool)
	Set(ctx context.Context, key string, payload []byte, ttl time.Duration) error
}

// CachedResponse is what gets serialized into the cache. Only public response
// data is stored; authenticated requests are never cached.
type CachedResponse struct {
	Status    int         `json:"status"`
	Header    http.Header `json:"header"`
	Body      []byte      `json:"body"`
	FinalURL  string      `json:"final_url"`
	Truncated bool        `json:"truncated,omitempty"`
}

// Client is ANON's polite HTTP client: bounded bodies, per-host concurrency
// and spacing, no automatic evasion, optional cache for unauthenticated GETs.
type Client struct {
	HTTP         *http.Client
	Cache        CacheStore
	CacheTTL     time.Duration
	Timeout      time.Duration
	UserAgent    string
	MaxBodyBytes int64
	Limiter      *HostLimiter
}

// NewClient builds a client with a tuned transport. A nil cache disables it.
func NewClient(cache CacheStore, cacheTTL, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	transport := &http.Transport{
		Proxy:       http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		// HTTP/1.1 is used deliberately: several legacy sites mishandle
		// HTTP/2 HEAD requests (sending DATA frames and logging protocol
		// errors). Keep-alives are disabled so servers that push unsolicited
		// data (DDoS-Guard challenge pages, late redirects) onto idle sockets
		// cannot pollute the scan or trigger net/http idle-channel diagnostics.
		ForceAttemptHTTP2:     false,
		DisableKeepAlives:     true,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
		ResponseHeaderTimeout: 0, // bounded by per-request context deadline
	}
	c := &Client{
		HTTP: &http.Client{
			Transport: transport,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 6 {
					return errors.New("stopped after 6 redirects")
				}
				return nil
			},
		},
		Cache:        cache,
		CacheTTL:     cacheTTL,
		Timeout:      timeout,
		UserAgent:    DefaultUserAgent,
		MaxBodyBytes: DefaultMaxBodyBytes,
		Limiter:      NewHostLimiter(3, 120*time.Millisecond),
	}
	if c.CacheTTL <= 0 {
		c.CacheTTL = 24 * time.Hour
	}
	return c
}

// RequestOptions configures one HTTP request.
type RequestOptions struct {
	Method       string
	Headers      map[string]string
	Body         []byte
	NoRedirect   bool
	Cache        bool
	Timeout      time.Duration
	MaxBodyBytes int64
}

// Response is the bounded result of a request.
type Response struct {
	Status    int
	Header    http.Header
	Body      []byte
	FinalURL  string
	FromCache bool
	Truncated bool
	Duration  time.Duration
}

// RequestError never contains full URLs, query strings or headers.
type RequestError struct {
	Method string
	Host   string
	Err    error
}

func (e *RequestError) Error() string {
	return fmt.Sprintf("%s %s: %v", e.Method, e.Host, e.Err)
}

func (e *RequestError) Unwrap() error { return e.Err }

func sanitizeTransportError(method, rawURL string, err error) error {
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		err = ue.Err
	}
	return &RequestError{Method: method, Host: helpers.HostFromURL(rawURL), Err: err}
}

func hasSensitiveHeader(h map[string]string) bool {
	for k := range h {
		switch strings.ToLower(k) {
		case "authorization", "cookie", "proxy-authorization", "x-api-key", "x-subscription-token", "hibp-api-key":
			return true
		}
	}
	return false
}

func cacheKey(method, rawURL string, headers map[string]string, noRedirect bool) string {
	var accept string
	for k, v := range headers {
		if strings.EqualFold(k, "Accept") {
			accept = v
		}
	}
	sum := sha256.Sum256([]byte(method + "\n" + rawURL + "\n" + accept + "\n" + fmt.Sprint(noRedirect)))
	return hex.EncodeToString(sum[:])
}

func cacheAllowed(resp *Response) bool {
	if resp.Status < 200 || resp.Status >= 300 {
		return false
	}
	cc := strings.ToLower(resp.Header.Get("Cache-Control"))
	return !strings.Contains(cc, "no-store") && !strings.Contains(cc, "private")
}

// Do performs a bounded HTTP request. Authentication headers disable caching.
func (c *Client) Do(ctx context.Context, rawURL string, opts RequestOptions) (*Response, error) {
	method := strings.ToUpper(strings.TrimSpace(opts.Method))
	if method == "" {
		method = http.MethodGet
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("invalid http(s) URL")
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = c.Timeout
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	maxBody := opts.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = c.MaxBodyBytes
	}
	if maxBody <= 0 {
		maxBody = DefaultMaxBodyBytes
	}
	useCache := opts.Cache && method == http.MethodGet && c.Cache != nil && !hasSensitiveHeader(opts.Headers) && c.CacheTTL > 0
	key := ""
	if useCache {
		key = cacheKey(method, rawURL, opts.Headers, opts.NoRedirect)
		if payload, ok := c.Cache.Get(ctx, key); ok {
			var cr CachedResponse
			if err := json.Unmarshal(payload, &cr); err == nil {
				return &Response{Status: cr.Status, Header: cr.Header, Body: cr.Body, FinalURL: cr.FinalURL, Truncated: cr.Truncated, FromCache: true}, nil
			}
		}
	}

	if c.Limiter != nil {
		release, err := c.Limiter.Acquire(ctx, u.Host)
		if err != nil {
			return nil, sanitizeTransportError(method, rawURL, err)
		}
		defer release()
	}

	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var bodyReader io.Reader
	if len(opts.Body) > 0 {
		bodyReader = bytes.NewReader(opts.Body)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, rawURL, bodyReader)
	if err != nil {
		return nil, &RequestError{Method: method, Host: u.Host, Err: errors.New("could not build request")}
	}
	ua := c.UserAgent
	if ua == "" {
		ua = DefaultUserAgent
	}
	req.Header.Set("User-Agent", ua)
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "*/*")
	}
	for k, v := range opts.Headers {
		req.Header.Set(k, v)
	}
	client := *c.HTTP
	if opts.NoRedirect {
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return nil, sanitizeTransportError(method, rawURL, err)
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if readErr != nil {
		return nil, sanitizeTransportError(method, rawURL, readErr)
	}
	truncated := false
	if int64(len(body)) > maxBody {
		body = body[:maxBody]
		truncated = true
	}
	out := &Response{
		Status:    resp.StatusCode,
		Header:    resp.Header.Clone(),
		Body:      body,
		FinalURL:  rawURL,
		Truncated: truncated,
		Duration:  time.Since(start),
	}
	if resp.Request != nil && resp.Request.URL != nil {
		out.FinalURL = resp.Request.URL.String()
	}
	if useCache && !truncated && cacheAllowed(out) {
		payload, err := json.Marshal(CachedResponse{Status: out.Status, Header: sanitizeHeadersForCache(out.Header), Body: out.Body, FinalURL: out.FinalURL, Truncated: out.Truncated})
		if err == nil {
			_ = c.Cache.Set(ctx, key, payload, c.CacheTTL)
		}
	}
	return out, nil
}

func sanitizeHeadersForCache(h http.Header) http.Header {
	out := http.Header{}
	for _, k := range []string{"Content-Type", "Cf-Mitigated", "Server", "Retry-After", "Location"} {
		if v := h.Values(k); len(v) > 0 {
			out[k] = append([]string(nil), v...)
		}
	}
	return out
}

// DoJSON performs a request and, for 2xx responses, decodes JSON into out.
// Non-2xx responses return *HTTPStatusError without embedding response bodies.
func (c *Client) DoJSON(ctx context.Context, method, rawURL string, headers map[string]string, body any, out any) (*Response, error) {
	h := make(map[string]string, len(headers)+2)
	for k, v := range headers {
		h[k] = v
	}
	if _, ok := headerLookup(h, "Accept"); !ok {
		h["Accept"] = "application/json"
	}
	var payload []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encode request body: %w", err)
		}
		payload = b
		if _, ok := headerLookup(h, "Content-Type"); !ok {
			h["Content-Type"] = "application/json"
		}
	}
	resp, err := c.Do(ctx, rawURL, RequestOptions{Method: method, Headers: h, Body: payload, Cache: true})
	if err != nil {
		return nil, err
	}
	if resp.Status < 200 || resp.Status >= 300 {
		return resp, &HTTPStatusError{StatusCode: resp.Status, Method: method, Host: helpers.HostFromURL(rawURL)}
	}
	if out != nil {
		if err := json.Unmarshal(resp.Body, out); err != nil {
			return resp, fmt.Errorf("decode JSON from %s: %w", helpers.HostFromURL(rawURL), err)
		}
	}
	return resp, nil
}

func headerLookup(h map[string]string, name string) (string, bool) {
	for k, v := range h {
		if strings.EqualFold(k, name) {
			return v, true
		}
	}
	return "", false
}

// HTTPStatusError describes a non-2xx HTTP response.
type HTTPStatusError struct {
	StatusCode int
	Method     string
	Host       string
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("%s %s returned HTTP %d", e.Method, e.Host, e.StatusCode)
}

// IsNotFound reports whether err is an HTTP 404/410 status error.
func IsNotFound(err error) bool {
	var se *HTTPStatusError
	return errors.As(err, &se) && (se.StatusCode == http.StatusNotFound || se.StatusCode == http.StatusGone)
}

// StatusCode extracts an HTTP status code from an error, or 0.
func StatusCode(err error) int {
	var se *HTTPStatusError
	if errors.As(err, &se) {
		return se.StatusCode
	}
	return 0
}

// HostLimiter bounds concurrent requests and spaces requests per host.
type HostLimiter struct {
	mu            sync.Mutex
	hosts         map[string]*hostLimiterEntry
	maxConcurrent int
	minInterval   time.Duration
}

type hostLimiterEntry struct {
	sem  chan struct{}
	mu   sync.Mutex
	next time.Time
}

// NewHostLimiter creates a limiter. maxConcurrent <= 0 defaults to 2.
func NewHostLimiter(maxConcurrent int, minInterval time.Duration) *HostLimiter {
	if maxConcurrent <= 0 {
		maxConcurrent = 2
	}
	return &HostLimiter{hosts: map[string]*hostLimiterEntry{}, maxConcurrent: maxConcurrent, minInterval: minInterval}
}

func (l *HostLimiter) entry(host string) *hostLimiterEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.hosts[host]
	if !ok {
		e = &hostLimiterEntry{sem: make(chan struct{}, l.maxConcurrent)}
		l.hosts[host] = e
	}
	return e
}

// Acquire reserves a slot for host and waits until the per-host spacing
// interval has elapsed. The returned function must be called exactly once.
func (l *HostLimiter) Acquire(ctx context.Context, host string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e := l.entry(host)
	select {
	case e.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	release := func() { <-e.sem }
	var wait time.Duration
	if l.minInterval > 0 {
		e.mu.Lock()
		now := time.Now()
		if e.next.After(now) {
			wait = time.Until(e.next)
			e.next = e.next.Add(l.minInterval)
		} else {
			e.next = now.Add(l.minInterval)
		}
		e.mu.Unlock()
	}
	if wait > 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-t.C:
		case <-ctx.Done():
			release()
			return nil, ctx.Err()
		}
	}
	return release, nil
}
