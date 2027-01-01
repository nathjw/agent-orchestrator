package automations

import (
	"context"
	"strconv"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// RunEvents observes insertion order, including late timer catch-up. It has
// no access to the scheduler's claim or launch operations.
type RunEvents struct {
	Store interface {
		AutomationRunHead(context.Context) (int64, error)
		AutomationRunEvents(context.Context, int64, int64) ([]domain.AutomationRun, error)
	}
}

// Describe exposes just the creating definition and kind of run.
func (RunEvents) Describe() domain.EventSource {
	return domain.EventSource{ID: "ao.run.created", Scope: "host", Fields: []domain.EventField{
		{Name: "automationId", Type: "text", Operators: []string{"equals", "differs"}},
		{Name: "source", Type: "text", Operators: []string{"equals", "differs"}},
	}}
}

// Poll returns new occurrences after the previous insertion sequence.
func (r RunEvents) Poll(ctx context.Context, cursor string, limit int) (domain.EventPage, error) {
	if cursor == "" {
		head, err := r.Store.AutomationRunHead(ctx)
		return domain.EventPage{NextCursor: strconv.FormatInt(head, 10)}, err
	}
	after, err := strconv.ParseInt(cursor, 10, 64)
	if err != nil {
		return domain.EventPage{}, err
	}
	rows, err := r.Store.AutomationRunEvents(ctx, after, int64(limit)+1)
	if err != nil {
		return domain.EventPage{}, err
	}
	page := domain.EventPage{NextCursor: cursor, More: len(rows) > limit}
	for _, row := range rows[:min(len(rows), limit)] {
		id := string(row.AutomationID)
		var origin []domain.AutomationID
		if row.Event != nil {
			origin = row.Event.Origin
		}
		page.Events = append(page.Events, domain.SourceEvent{
			ID: string(row.ID), OccurredAt: row.CreatedAt, Origin: append(origin, row.AutomationID),
			Fields: map[string]domain.EventValue{"automationId": {Text: &id}, "source": {Text: &row.Source}},
		})
		page.NextCursor = strconv.FormatInt(row.Sequence, 10)
	}
	return page, nil
}
