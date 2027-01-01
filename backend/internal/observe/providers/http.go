package providers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/tracker/httpkit"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

var (
	errRead    = errors.New("read_failed")
	errRevoked = errors.New("access_revoked")
	errRotated = errors.New("credential_changed")
	errExpired = errors.New("history_expired")
)

type limited struct{ until time.Time }

func (*limited) Error() string { return "rate_limited" }

// One budget per endpoint host, shared across accounts, resources and probes.
type budget struct {
	host           string
	store          CooldownStore
	mu             sync.Mutex
	reset, blocked time.Time
	left           int
}

func (b *budget) take(now time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if now.Before(b.blocked) {
		return &limited{b.blocked}
	}
	if !now.Before(b.reset) {
		b.reset = now.Add(time.Minute)
		b.left = 60
	}
	if b.left == 0 {
		return &limited{b.reset}
	}
	b.left--
	return nil
}

func (b *budget) backoff(ctx context.Context, resp *http.Response, now time.Time) error {
	hints := httpkit.BuildRateLimitError(resp, "", nil)
	until := now.Add(hints.RetryAfter)
	if date, err := http.ParseTime(resp.Header.Get("Retry-After")); err == nil && date.After(until) {
		until = date
	}
	if hints.ResetAt.After(until) && hints.ResetAt.Year() <= 9999 {
		until = hints.ResetAt
	}
	if b.host == (linearAPI{}).host() {
		for _, key := range []string{"Requests", "Endpoint-Requests", "Complexity"} {
			reset, _ := strconv.ParseInt(resp.Header.Get("X-RateLimit-"+key+"-Reset"), 10, 64)
			if t := time.UnixMilli(reset); t.After(until) && t.Year() <= 9999 {
				until = t
			}
		}
	}
	if !until.After(now) {
		until = now.Add(time.Minute)
	}
	until = b.blockUntil(until)
	if b.store != nil {
		// The provider has already imposed the deadline even if the operator
		// canceled a probe. Persist it without saving any probe result.
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if err := b.store.ExtendProviderCooldown(saveCtx, b.host, until); err != nil {
			return errRead
		}
	}
	return &limited{until}
}

func (b *budget) blockUntil(until time.Time) time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	if until.After(b.blocked) {
		b.blocked = until
	}
	return b.blocked
}

type responsePage struct {
	data []byte
	more bool
}

func (r *Reader) get(ctx context.Context, path, token string) (responsePage, error) {
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return responsePage{}, errRead
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+r.adapter.host()+path, nil)
	if err != nil || req.URL.Host != r.adapter.host() || req.URL.User != nil {
		return responsePage{}, errRead
	}
	return r.request(ctx, req, token)
}

func (r *Reader) request(ctx context.Context, req *http.Request, token string) (responsePage, error) {
	if err := r.budget.take(r.clock()); err != nil {
		return responsePage{}, err
	}
	req.Header.Set("Accept", "application/json")
	r.adapter.authorize(req, token)
	client := http.Client{Transport: r.transport, Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return responsePage{}, context.DeadlineExceeded
		}
		return responsePage{}, errRead
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 && resp.Header.Get("Retry-After") != "" {
		return responsePage{}, r.budget.backoff(ctx, resp, r.clock())
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusBadRequest:
		if r.spec.ID != domain.LinearLabelSource {
			return responsePage{}, errRead
		}
	case http.StatusTooManyRequests:
		return responsePage{}, r.budget.backoff(ctx, resp, r.clock())
	case http.StatusForbidden:
		if resp.Header.Get("Retry-After") != "" || resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("RateLimit-Remaining") == "0" {
			return responsePage{}, r.budget.backoff(ctx, resp, r.clock())
		}
		// Classification only. Never return provider diagnostics to callers.
		data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
		if err != nil {
			return responsePage{}, errRead
		}
		if r.adapter.secondaryLimit(data) {
			return responsePage{}, r.budget.backoff(ctx, resp, r.clock())
		}
		return responsePage{}, errRevoked
	case http.StatusUnauthorized, http.StatusNotFound:
		return responsePage{}, errRevoked
	case http.StatusGone:
		return responsePage{}, errExpired
	default:
		return responsePage{}, errRead
	}
	const maxBytes = 4 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil || len(data) > maxBytes {
		return responsePage{}, errRead
	}
	if r.spec.ID == domain.LinearLabelSource {
		if err := r.linearErrors(ctx, resp, data); err != nil {
			return responsePage{}, err
		}
		return responsePage{data: data}, nil
	}
	// Use pagination headers only as a hint. Neither a next link nor any
	// returned page number controls the next request's URL.
	more := resp.Header.Get("X-Next-Page") != "" || httpkit.ParseLinkNext(resp.Header.Get("Link"), "https://"+r.adapter.host()) != ""
	return responsePage{data: data, more: more}, nil
}
