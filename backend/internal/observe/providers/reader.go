package providers

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/scm/scmtoken"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Reader implements the automation source contract. All mutable poll
// positions live in the store, independently of subscriber checkpoints.
type Reader struct {
	spec      domain.EventSource
	account   int64
	adapter   adapter
	tokens    scmtoken.Source
	budget    *budget
	clock     func() time.Time
	transport http.RoundTripper
}

// Describe exposes only the normalized fields, resource and opaque scope.
func (r *Reader) Describe() domain.EventSource { return r.spec }

// RestoreBackoff applies saved rate limits to sibling resources before
// the daemon starts polling or accepting test reads.
func (r *Reader) RestoreBackoff(health domain.SourceHealth) {
	if health.Failure == "rate_limited" && health.NextPollAt != nil {
		r.budget.blockUntil(*health.NextPollAt)
	}
}

// High advances only at the end of a sweep. Through freezes the upper bound
// across restarts and failed pages. Re-read the overlap on the next sweep so
// late updates can be discovered even below the previous high watermark.
type cursor struct {
	High    time.Time
	Through time.Time
	Page    int
}

const (
	overlap  = 10 * time.Minute
	history  = 7 * 24 * time.Hour
	maxPages = 200
)

// Poll reads one page using a fresh credential snapshot and the last committed cursor.
func (r *Reader) Poll(ctx context.Context, raw string, limit int) (domain.EventPage, error) {
	now := r.clock().UTC().Truncate(time.Second)
	var c cursor
	if raw == "" {
		c = cursor{High: now, Page: 1}
	} else {
		if json.Unmarshal([]byte(raw), &c) != nil || c.High.IsZero() || c.Page < 1 || c.Page > maxPages || c.High.Before(now.Add(-history)) || c.High.After(now) ||
			c.Page > 1 && (c.Through.Before(c.High) || c.Through.After(now)) {
			return domain.EventPage{}, errExpired
		}
	}
	if c.Page == 1 {
		c.Through = now
	}
	since := c.High.Add(-overlap)
	token, err := r.tokens.Token(ctx)
	if err != nil || token == "" {
		return domain.EventPage{}, errRevoked
	}
	// Pin the same secret to both requests. Never fall back to the agent's
	// environment or the CLI's current account on an authentication failure.
	user, err := r.get(ctx, r.adapter.accountPath(), token)
	if err != nil {
		return domain.EventPage{}, err
	}
	var identity struct {
		ID int64 `json:"id"`
	}
	if json.Unmarshal(user.data, &identity) != nil || identity.ID != r.account {
		return domain.EventPage{}, errRevoked
	}
	body, err := r.get(ctx, r.adapter.pagePath(r.spec.Resource, since, c.Page, limit), token)
	if err != nil {
		return domain.EventPage{}, err
	}
	events, more, err := r.adapter.decode(body.data, limit)
	if err != nil {
		return domain.EventPage{}, err
	}
	if current, err := r.tokens.Token(ctx); err != nil || current == "" {
		return domain.EventPage{}, errRevoked
	} else if current != token {
		return domain.EventPage{}, errRotated
	}
	more = more || body.more
	page := domain.EventPage{More: more, RetainSince: since}
	for _, event := range events {
		if !event.OccurredAt.Before(since) && !event.OccurredAt.After(c.Through) {
			page.Events = append(page.Events, event)
		}
	}
	if more {
		c.Page++
	} else {
		c = cursor{High: c.Through, Page: 1}
		page.RetainSince = c.High.Add(-overlap)
	}
	next, err := json.Marshal(c)
	if err != nil {
		return domain.EventPage{}, errRead
	}
	page.NextCursor = string(next)
	return page, nil
}

// Schedule returns only bounded public failure codes. A failed page leaves
// the stored cursor untouched. Provider deadlines are lower bounds, including
// when a test read consumed the last request in a host budget.
func (r *Reader) Schedule(pos domain.SourcePosition, page domain.EventPage, err error, now time.Time) (*time.Time, string, bool) {
	code := ""
	delay := time.Minute
	var limit *limited
	if err != nil {
		code = "read_failed"
		delay = 15 * time.Second << min(pos.Failures, 6)
		switch {
		case errors.Is(err, errExpired):
			return nil, "history_expired", true
		case errors.Is(err, errRevoked):
			code, delay = "access_revoked", 15*time.Minute
		case errors.Is(err, errRotated):
			code, delay = "credential_changed", 15*time.Second
		case errors.Is(err, context.DeadlineExceeded):
			code = "timeout"
		case errors.As(err, &limit):
			code = "rate_limited"
		}
	} else if page.More {
		delay = 0
	}
	next := now.Add(delay)
	if limit != nil && limit.until.After(next) {
		next = limit.until
	}
	next = next.Add(rand.N(5 * time.Second))
	return &next, code, false
}
