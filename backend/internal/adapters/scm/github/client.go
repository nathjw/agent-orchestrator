package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

const (
	defaultRESTBaseURL = "https://api.github.com"
	defaultGraphQLURL  = "https://api.github.com/graphql"
	defaultUserAgent   = "ao-agent-orchestrator/scm-github"
)

// Sentinel errors. Provider-level callers should match on these via
// errors.Is; the orchestrator's lifecycle code is intentionally insulated
// from raw HTTP status codes.
var (
	ErrNotFound    = ports.ErrSCMNotFound
	ErrAuthFailed  = errors.New("github scm: authentication failed")
	ErrRateLimited = errors.New("github scm: rate limited")
	// errGraphQL marks a GraphQL error payload that is not an auth, rate-limit,
	// or not-found failure. For a mutation it is the provider refusing the
	// request.
	errGraphQL = errors.New("github scm: graphql error")
)

// RateLimitError carries the structured backoff hints from a rate-limit
// response. Callers that want to back off intelligently can extract
// ResetAt / RetryAfter via errors.As; callers that only need the category
// can use errors.Is(err, ErrRateLimited).
type RateLimitError struct {
	ResetAt    time.Time
	RetryAfter time.Duration
	Message    string
}

// Error formats the rate-limit error for logs.
func (e *RateLimitError) Error() string {
	if e == nil {
		return ErrRateLimited.Error()
	}
	if e.Message != "" {
		return "github scm: rate limited: " + e.Message
	}
	return ErrRateLimited.Error()
}

// Is lets errors.Is match a *RateLimitError against ErrRateLimited.
func (e *RateLimitError) Is(target error) bool { return target == ErrRateLimited }

// ClientOptions configures a Client. Production code sets Token alone;
// tests inject HTTPClient and the URL fields to point at an httptest fake.
type ClientOptions struct {
	HTTPClient *http.Client
	Token      TokenSource
	RESTBase   string
	GraphQLURL string
	UserAgent  string
}

// Client is the HTTP wrapper. It owns:
//   - bearer-token injection (with cache invalidation on auth failures),
//   - ETag cache for REST GETs (so the second observation of the same PR
//     burns a free 304 instead of a fresh payload), and
//   - sentinel-error classification so callers don't switch on status codes.
type Client struct {
	http       *http.Client
	tokens     TokenSource
	restBase   string
	graphqlURL string
	userAgent  string

	mu         sync.Mutex
	cache      map[string]cachedResponse
	cacheOrder []string // insertion order for FIFO eviction
	cacheBytes int      // total size of cached response bodies
}

type cachedResponse struct {
	etag string
	body []byte
}

const (
	cacheMaxEntries   = 512
	cacheMaxBytes     = 32 << 20
	cacheMaxBodyBytes = 1 << 20
)

// NewClient returns a Client. It is intentionally tolerant of nil
// dependencies: production passes a TokenSource; tests sometimes leave it
// nil and supply Bearer-less fakes.
func NewClient(opts ClientOptions) *Client {
	c := &Client{
		http:       opts.HTTPClient,
		tokens:     opts.Token,
		restBase:   opts.RESTBase,
		graphqlURL: opts.GraphQLURL,
		userAgent:  opts.UserAgent,
		cache:      make(map[string]cachedResponse),
	}
	if c.http == nil {
		c.http = &http.Client{Timeout: 30 * time.Second}
	}
	if c.restBase == "" {
		c.restBase = defaultRESTBaseURL
	}
	if c.graphqlURL == "" {
		c.graphqlURL = defaultGraphQLURL
	}
	if c.userAgent == "" {
		c.userAgent = defaultUserAgent
	}
	return c
}

// RESTResponse is what doREST returns to the Provider. NotModified=true
// means the cached body is being served; the byte slice is unchanged from
// the previous fresh fetch.
type RESTResponse struct {
	// Only set for failures before the HTTP transport takes ownership.
	// A zero status alone can also mean a lost response.
	notSent     bool
	StatusCode  int
	NotModified bool
	ETag        string
	Body        []byte
}

// doRESTWithETag performs one REST GET with an explicit caller-owned ETag.
// Unlike doREST, it does not replay cached bodies or mutate the client's
// internal compatibility cache; it exists for the provider-neutral SCM observer,
// whose ETag cache belongs to the observer orchestration layer.
func (c *Client) doRESTWithETag(ctx context.Context, path string, q url.Values, etag string) (RESTResponse, error) {
	u, err := c.restURL(path, q)
	if err != nil {
		return RESTResponse{}, fmt.Errorf("github scm: build %s URL: %w", path, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return RESTResponse{}, fmt.Errorf("github scm: build GET %s request: %w", path, err)
	}
	setRESTHeaders(req, c.userAgent)
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if err := c.authorize(ctx, req); err != nil {
		return RESTResponse{}, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return RESTResponse{}, fmt.Errorf("github scm: GET %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotModified {
		return RESTResponse{StatusCode: resp.StatusCode, NotModified: true, ETag: firstNonEmptyHeader(resp.Header.Get("ETag"), etag)}, nil
	}
	b, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return RESTResponse{}, fmt.Errorf("github scm: read %s body: %w", path, readErr)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return RESTResponse{StatusCode: resp.StatusCode, ETag: resp.Header.Get("ETag"), Body: b}, nil
	}
	err = classifyError(resp, b)
	if errors.Is(err, ErrAuthFailed) {
		c.invalidateToken()
	}
	return RESTResponse{StatusCode: resp.StatusCode, Body: b}, err
}

// doREST performs one REST request with ETag-aware caching. The cache is
// scoped to the (method, path, query) tuple so repeated PR observations
// against the same endpoint replay from the cache while observations of a
// different PR don't share state. Only GET requests participate in the
// cache — mutating methods would mis-replay 304s as the previous payload.
func (c *Client) doREST(ctx context.Context, method, path string, q url.Values, body any) (RESTResponse, error) {
	cacheable := method == http.MethodGet
	cacheKey := method + " " + path + "?" + q.Encode()
	var prev cachedResponse
	if cacheable {
		c.mu.Lock()
		prev = c.cache[cacheKey]
		c.mu.Unlock()
	}

	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return RESTResponse{notSent: true}, fmt.Errorf("github scm: encode %s %s body: %w", method, path, err)
		}
		rdr = bytes.NewReader(b)
	}

	u, err := c.restURL(path, q)
	if err != nil {
		return RESTResponse{notSent: true}, fmt.Errorf("github scm: build %s URL: %w", path, err)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rdr)
	if err != nil {
		return RESTResponse{notSent: true}, fmt.Errorf("github scm: build %s %s request: %w", method, path, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	setRESTHeaders(req, c.userAgent)
	if prev.etag != "" {
		req.Header.Set("If-None-Match", prev.etag)
	}
	if err := c.authorize(ctx, req); err != nil {
		return RESTResponse{notSent: true}, err
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return RESTResponse{}, fmt.Errorf("github scm: %s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if cacheable && resp.StatusCode == http.StatusNotModified {
		if prev.etag == "" {
			return RESTResponse{}, fmt.Errorf("github scm: unexpected 304 for %s without a cached response", path)
		}
		// A concurrent request can replace or evict the entry while the GET
		// is in flight. Only rotate the validator of the version we sent.
		newETag := firstNonEmptyHeader(resp.Header.Get("ETag"), prev.etag)
		if newETag != prev.etag {
			c.mu.Lock()
			if current := c.cache[cacheKey]; current.etag == prev.etag {
				current.etag = newETag
				c.cache[cacheKey] = current
			}
			c.mu.Unlock()
		}
		return RESTResponse{StatusCode: resp.StatusCode, NotModified: true, ETag: newETag, Body: prev.body}, nil
	}

	b, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return RESTResponse{}, fmt.Errorf("github scm: read %s body: %w", path, readErr)
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		etag := resp.Header.Get("ETag")
		if cacheable {
			c.storeCacheEntry(cacheKey, etag, b)
		}
		return RESTResponse{StatusCode: resp.StatusCode, ETag: etag, Body: b}, nil
	}

	err = classifyError(resp, b)
	if errors.Is(err, ErrAuthFailed) {
		c.invalidateToken()
	}
	return RESTResponse{StatusCode: resp.StatusCode, Body: b}, err
}

type graphQLError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Path    []any  `json:"path"`
}

// doGraphQL posts one GraphQL request and returns the decoded data map
// (the "data" field). Top-level GraphQL errors are surfaced as Go errors
// classified by the same sentinels as REST.
func (c *Client) doGraphQL(ctx context.Context, query string, variables map[string]any) (map[string]any, error) {
	payload := map[string]any{"query": query}
	if variables != nil {
		payload["variables"] = variables
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("github scm: encode graphql body: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.graphqlURL, bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("github scm: build graphql request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	if err := c.authorize(ctx, req); err != nil {
		return nil, err
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github scm: POST graphql: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return nil, fmt.Errorf("github scm: read graphql body: %w", readErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		err := classifyError(resp, respBody)
		if errors.Is(err, ErrAuthFailed) {
			c.invalidateToken()
		}
		return nil, err
	}
	var decoded struct {
		Data   map[string]any `json:"data"`
		Errors []graphQLError `json:"errors"`
	}
	if err := json.Unmarshal(respBody, &decoded); err != nil {
		return nil, fmt.Errorf("github scm: decode graphql response: %w", err)
	}
	// A token without Actions read access gets an error on every
	// checkSuite.workflowRun it touches, with that field nulled and the rest of
	// the data intact. The field only lets latestCheckRuns match reruns, which
	// keeps runs without it, so it must not fail the whole fetch.
	//
	// A token without Checks read access, such as a fine-grained personal access
	// token, which cannot be granted it, gets FORBIDDEN on every CheckRun node in
	// statusCheckRollup, with the node nulled. The rollup state and status
	// contexts stay readable, so the fetch must not fail either.
	decoded.Errors = slices.DeleteFunc(decoded.Errors, func(e graphQLError) bool {
		return slices.Contains(e.Path, any("workflowRun")) ||
			(e.Type == "FORBIDDEN" && slices.Contains(e.Path, any("statusCheckRollup")))
	})
	if len(decoded.Errors) > 0 {
		msg := decoded.Errors[0].Message
		low := strings.ToLower(msg)
		switch {
		case strings.Contains(low, "rate limit") || strings.Contains(low, "abuse"):
			return decoded.Data, &RateLimitError{Message: msg}
		case strings.Contains(low, "bad credentials") || strings.Contains(low, "credentials"):
			c.invalidateToken()
			return decoded.Data, fmt.Errorf("%w: %s", ErrAuthFailed, msg)
		case strings.Contains(low, "could not resolve") || strings.Contains(low, "not found"):
			return decoded.Data, fmt.Errorf("%w: %s", ErrNotFound, msg)
		default:
			return decoded.Data, fmt.Errorf("%w: %s", errGraphQL, msg)
		}
	}
	return decoded.Data, nil
}

// fetchPlainText is a small REST helper used for the job-log endpoint,
// which returns text/plain rather than JSON. It does NOT participate in
// the ETag cache (logs are append-only and tiny enough that re-fetch is
// cheap; caching would just inflate memory for no win).
func (c *Client) fetchPlainText(ctx context.Context, path string) ([]byte, error) {
	u, err := c.restURL(path, nil)
	if err != nil {
		return nil, fmt.Errorf("github scm: build %s URL: %w", path, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("github scm: build %s request: %w", path, err)
	}
	// The /actions/jobs/{id}/logs endpoint validates the Accept header
	// before issuing its 302 to the log blob; sending text/plain here
	// gets a 406. The canonical Accept for the GitHub REST API is the
	// vnd.github+json media type — the redirected blob serves the
	// actual text/plain regardless of what we asked for.
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", c.userAgent)
	if err := c.authorize(ctx, req); err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github scm: GET %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return nil, fmt.Errorf("github scm: read %s body: %w", path, readErr)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return body, nil
	}
	return nil, classifyError(resp, body)
}

// An uncacheable replacement also invalidates the previous validator. Keep
// only an exact-sized copy so the byte budget accounts for the whole buffer.
func (c *Client) storeCacheEntry(cacheKey, etag string, body []byte) {
	cacheable := etag != "" && len(body) <= cacheMaxBodyBytes
	var saved []byte
	if cacheable {
		saved = make([]byte, len(body))
		copy(saved, body)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	prev, exists := c.cache[cacheKey]
	c.cacheBytes -= len(prev.body)
	if !cacheable {
		if exists {
			delete(c.cache, cacheKey)
			i := slices.Index(c.cacheOrder, cacheKey)
			c.cacheOrder = slices.Delete(c.cacheOrder, i, i+1)
		}
		return
	}
	if !exists {
		c.cacheOrder = append(c.cacheOrder, cacheKey)
	}
	c.cache[cacheKey] = cachedResponse{etag: etag, body: saved}
	c.cacheBytes += len(saved)
	for len(c.cache) > cacheMaxEntries || c.cacheBytes > cacheMaxBytes {
		evict := c.cacheOrder[0]
		c.cacheOrder[0] = ""
		c.cacheOrder = c.cacheOrder[1:]
		c.cacheBytes -= len(c.cache[evict].body)
		delete(c.cache, evict)
	}
}

// AuthorizeREST sets the SCM request headers for readers that own their
// transport, response limits and credential snapshot.
func AuthorizeREST(req *http.Request, token string) {
	setRESTHeaders(req, defaultUserAgent)
	setBearer(req, token)
}

func setRESTHeaders(req *http.Request, userAgent string) {
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", userAgent)
}

func setBearer(req *http.Request, token string) {
	req.Header.Set("Authorization", "Bearer "+token)
}

func (c *Client) authorize(ctx context.Context, req *http.Request) error {
	if c.tokens == nil {
		return nil
	}
	token, err := c.tokens.Token(ctx)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrAuthFailed, err)
	}
	setBearer(req, token)
	return nil
}

func (c *Client) invalidateToken() {
	if inv, ok := c.tokens.(interface{ InvalidateToken() }); ok {
		inv.InvalidateToken()
	}
}

func (c *Client) restURL(path string, q url.Values) (string, error) {
	base, err := url.Parse(c.restBase)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	base.Path = strings.TrimSuffix(base.Path, "/") + path
	if q != nil {
		base.RawQuery = q.Encode()
	}
	return base.String(), nil
}

func classifyError(resp *http.Response, body []byte) error {
	msg := githubMessage(body)
	switch resp.StatusCode {
	case http.StatusNotFound:
		return fmt.Errorf("%w: %s", ErrNotFound, msg)
	case http.StatusTooManyRequests:
		return rateLimited(resp, msg)
	case http.StatusUnauthorized:
		return fmt.Errorf("%w: %s", ErrAuthFailed, msg)
	case http.StatusForbidden:
		// GitHub returns 403 for primary rate-limit exhaustion, for
		// secondary/abuse limits, and for genuine auth/permission failures.
		// Disambiguate by signal: primary limit sets X-RateLimit-Remaining=0;
		// secondary/abuse sets Retry-After (often without the Remaining
		// header); either case mentions "rate limit" / "abuse" in the body.
		// Everything else is an auth/permission failure.
		if isRateLimited(resp, msg) {
			return rateLimited(resp, msg)
		}
		return fmt.Errorf("%w: %s", ErrAuthFailed, msg)
	}
	return fmt.Errorf("github scm: %d %s", resp.StatusCode, msg)
}

func isRateLimited(resp *http.Response, msg string) bool {
	if rem := resp.Header.Get("X-RateLimit-Remaining"); rem != "" {
		if n, err := strconv.Atoi(rem); err == nil && n == 0 {
			return true
		}
	}
	if resp.Header.Get("Retry-After") != "" {
		return true
	}
	low := strings.ToLower(msg)
	return strings.Contains(low, "rate limit") || strings.Contains(low, "abuse detection") || strings.Contains(low, "secondary rate")
}

func rateLimited(resp *http.Response, msg string) error {
	e := &RateLimitError{Message: msg}
	if reset := resp.Header.Get("X-RateLimit-Reset"); reset != "" {
		if sec, err := strconv.ParseInt(reset, 10, 64); err == nil && sec > 0 {
			e.ResetAt = time.Unix(sec, 0)
		}
	}
	if ra := resp.Header.Get("Retry-After"); ra != "" {
		if sec, err := strconv.Atoi(ra); err == nil && sec >= 0 {
			e.RetryAfter = time.Duration(sec) * time.Second
		}
	}
	return e
}

func githubMessage(body []byte) string {
	var p struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &p) == nil && p.Message != "" {
		return p.Message
	}
	return strings.TrimSpace(string(body))
}

func firstNonEmptyHeader(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
