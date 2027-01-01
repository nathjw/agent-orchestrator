package providers

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/scm/scmtoken"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Reader implements the automation source contract. All mutable poll
// positions live in the store, independently of subscriber checkpoints.
type Reader struct {
	spec         domain.EventSource
	repositories map[string]string // allowlisted Actions repositories sharing this credential
	account      string
	adapter      adapter
	tokens       scmtoken.Source
	budget       *budget
	clock        func() time.Time
	transport    http.RoundTripper
}

// Describe exposes only the normalized fields, resource and opaque scope.
func (r *Reader) Describe() domain.EventSource { return r.spec }

// High advances only at the end of a sweep. Through freezes the upper bound
// across restarts and failed pages. Re-read the overlap on the next sweep so
// late updates can be discovered even below the previous high watermark.
type cursor struct {
	High     time.Time
	Through  time.Time
	Page     int
	Previous string
	Restarts int
	Workflow *workflowWindow `json:",omitempty"`
}

type decodedPage struct {
	events      []domain.SourceEvent
	more        bool
	fingerprint string
	pending     time.Time
	split       bool
}

const (
	overlap  = 10 * time.Minute
	history  = 7 * 24 * time.Hour
	maxPages = 200
)

// Poll reads one page using a fresh credential snapshot and the last committed cursor.
func (r *Reader) Poll(ctx context.Context, raw string, limit int) (domain.EventPage, error) {
	if r.spec.ID == domain.LinearLabelSource {
		return r.pollLinear(ctx, raw, limit)
	}
	api, ok := r.adapter.(offsetAdapter)
	if !ok {
		return domain.EventPage{}, errRead
	}
	now := r.clock().UTC()
	var c cursor
	if raw == "" {
		c = cursor{High: now, Page: 1}
	} else {
		if json.Unmarshal([]byte(raw), &c) != nil || c.High.IsZero() || c.Page < 1 || c.Page > maxPages || c.High.Before(now.Add(-history)) || c.High.After(now) ||
			(c.Page > 1 || c.Restarts > 0) && (c.Through.Before(c.High) || c.Through.After(now)) {
			return domain.EventPage{}, errExpired
		}
	}
	if raw != "" && (c.Workflow != nil) != (r.spec.ID == domain.WorkflowRunSource) {
		return domain.EventPage{}, errExpired
	}
	if c.Page == 1 && c.Restarts == 0 && (c.Workflow == nil || c.Workflow.Start.IsZero()) {
		c.Through = now
	}
	since := c.High.Add(-overlap)
	if r.spec.ID == domain.WorkflowRunSource {
		if c.Workflow == nil {
			c.Workflow = &workflowWindow{Since: c.High.Add(-rerunWindow)}
		}
		if c.Workflow.Start.IsZero() {
			c.Workflow.Start, c.Workflow.End = c.Workflow.Since, c.Through
		}
		since = c.Workflow.Since
	}
	_, opening := api.(githubOpening)
	preserveObservations := c.Workflow != nil || opening
	if preserveObservations {
		// A boundary recheck can reveal a first observation. Leave
		// room for both responses within the scheduler's event limit.
		limit = max(1, limit/2)
	}
	token, err := r.credential(ctx)
	if err != nil {
		return domain.EventPage{}, err
	}
	read := func(number int) (decodedPage, error) {
		return api.readPage(ctx, r, c, number, limit, token)
	}
	currentPage, err := read(c.Page)
	if err != nil {
		return domain.EventPage{}, err
	}
	page := domain.EventPage{FrozenCutoff: true, More: currentPage.more, RetainSince: since}
	if preserveObservations {
		page.DeliverThrough = c.Through
		page.Events = currentPage.events
		if c.Workflow != nil {
			c.Workflow.track(currentPage.pending)
		}
	}
	// Offset pagination has no snapshot. Check the preceding page *after*
	// fetching this one, so a deletion that moved a row across the boundary
	// cannot silently advance High. Only the ordered ID digest is persisted.
	shifted := false
	if c.Page > 1 {
		previous, err := read(c.Page - 1)
		if err != nil {
			return domain.EventPage{}, err
		}
		shifted = previous.fingerprint != c.Previous
		if preserveObservations {
			page.Events = append(page.Events, previous.events...)
			if c.Workflow != nil {
				c.Workflow.track(previous.pending)
			}
		}
	}
	if err := r.checkCredential(ctx, token); err != nil {
		return domain.EventPage{}, err
	}
	if currentPage.split {
		if err := c.Workflow.split(); err != nil {
			// A saturated second cannot be split. Journal the observed
			// attempts and flag lost coverage without finishing a baseline.
			page.Gap, page.More = true, false
		} else {
			c.Page, c.Previous, page.More = 1, "", true
		}
	} else if shifted {
		// Re-read the original interval. Already committed identities are
		// deduplicated by the journal. Bound retries on a busy resource.
		if c.Restarts >= 3 {
			return domain.EventPage{}, errExpired
		}
		c.Page, c.Previous = 1, ""
		c.Restarts++
		page.More = true
	} else {
		if !preserveObservations {
			for _, event := range currentPage.events {
				if !event.OccurredAt.Before(since) && !event.OccurredAt.After(c.Through) {
					page.Events = append(page.Events, event)
				}
			}
		}
		if page.More {
			c.Page++
			c.Previous = currentPage.fingerprint
		} else if c.Workflow != nil {
			page.More = c.Workflow.advance(c.Through)
			c.Page, c.Previous, c.Restarts = 1, "", 0
			if !page.More {
				c.High, c.Through = c.Through, time.Time{}
				page.RetainSince = c.Workflow.Since
			}
		} else {
			c = cursor{High: c.Through, Page: 1}
			page.RetainSince = c.High.Add(-overlap)
		}
	}
	next, err := json.Marshal(c)
	if err != nil {
		return domain.EventPage{}, errRead
	}
	page.NextCursor = string(next)
	return page, nil
}

func (r *Reader) credential(ctx context.Context) (string, error) {
	token, err := r.tokens.Token(ctx)
	if err != nil || token == "" {
		return "", errRevoked
	}
	// Pin the same secret to every request in the poll. Never fall back to the agent's
	// environment or the CLI's current account on an authentication failure.
	api, ok := r.adapter.(offsetAdapter)
	if !ok {
		return "", errRead
	}
	user, err := r.get(ctx, api.accountPath(), token)
	if err != nil {
		return "", err
	}
	var identity struct {
		ID int64 `json:"id"`
	}
	if json.Unmarshal(user.data, &identity) != nil || strconv.FormatInt(identity.ID, 10) != r.account {
		return "", errRevoked
	}
	return token, nil
}

func (r *Reader) checkCredential(ctx context.Context, token string) error {
	if current, err := r.tokens.Token(ctx); err != nil || current == "" {
		return errRevoked
	} else if current != token {
		return errRotated
	}
	return nil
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
	} else if page.Gap {
		// A successful partial page must commit its events with the gap.
		return nil, "", true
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
