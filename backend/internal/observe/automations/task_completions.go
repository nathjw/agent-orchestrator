package automations

import (
	"context"
	"net/url"
	"strconv"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// TaskCompletions reads a single source project, independent of the launch target.
type TaskCompletions struct {
	Scope string
	Store interface {
		TaskCompletionHead(context.Context, string) (int64, error)
		TaskCompletionEvents(context.Context, string, int64, int64) ([]domain.TaskCompletion, error)
	}
}

// Describe includes synthetic samples suitable for the common preview API.
func (r TaskCompletions) Describe() domain.EventSource {
	spec := domain.EventSource{
		ID: domain.TaskCompletionSource, Scope: r.Scope, Permission: "automation.task-completions.read",
		ExcludeAutomationOrigin: true,
		Required: []domain.EventPredicate{
			{Field: "projectId", Operator: "equals", Value: domain.EventValue{Text: &r.Scope}},
			{Field: "outcome", Operator: "equals", Value: domain.EventValue{Text: new(string(domain.TaskCompleted))}},
			{Field: "automationOrigin", Operator: "equals", Value: domain.EventValue{Boolean: new(false)}},
		},
	}
	for _, name := range []string{"projectId", "taskId", "taskType", "outcome", "completionReason", "taskLink", "epoch", "automationOrigin"} {
		typ := "text"
		switch name {
		case "epoch":
			typ = "integer"
		case "automationOrigin":
			typ = "boolean"
		}
		spec.Fields = append(spec.Fields, domain.EventField{Name: name, Type: typ, Operators: []string{"equals", "differs"}})
	}
	sample := domain.TaskCompletion{TaskID: "example-1", Epoch: 1, TaskType: domain.TaskImplementation, Reason: "accepted", CompletedAt: time.Unix(1, 0).UTC()}
	spec.Examples = append(spec.Examples, r.event(sample))
	sample.TaskID, sample.TaskType = "example-2", domain.TaskPlanning
	spec.Examples = append(spec.Examples, r.event(sample))
	sample.TaskID, sample.AutomationOrigin = "example-3", true
	spec.Examples = append(spec.Examples, r.event(sample))
	return spec
}

func (r TaskCompletions) event(row domain.TaskCompletion) domain.SourceEvent {
	task := string(row.TaskID)
	link := "ao://sessions/" + url.PathEscape(r.Scope) + "/" + url.PathEscape(task)
	return domain.SourceEvent{
		ID: task + ":" + strconv.FormatInt(row.Epoch, 10), Sequence: row.Sequence, OccurredAt: row.CompletedAt,
		Fields: map[string]domain.EventValue{
			"taskId": {Text: &task}, "epoch": {Integer: &row.Epoch}, "projectId": {Text: &r.Scope},
			"taskType": {Text: new(string(row.TaskType))}, "outcome": {Text: new(string(domain.TaskCompleted))},
			"completionReason": {Text: &row.Reason}, "taskLink": {Text: &link}, "automationOrigin": {Boolean: &row.AutomationOrigin},
		},
	}
}

// Poll advances by commit order. A fresh subscription already has a saved
// position so a completion before the daemon's first tick cannot be lost.
func (r TaskCompletions) Poll(ctx context.Context, cursor string, limit int) (domain.EventPage, error) {
	if cursor == "" {
		head, err := r.Store.TaskCompletionHead(ctx, r.Scope)
		return domain.EventPage{NextCursor: strconv.FormatInt(head, 10)}, err
	}
	after, err := strconv.ParseInt(cursor, 10, 64)
	if err != nil {
		return domain.EventPage{}, err
	}
	rows, err := r.Store.TaskCompletionEvents(ctx, r.Scope, after, int64(limit)+1)
	if err != nil {
		return domain.EventPage{}, err
	}
	page := domain.EventPage{NextCursor: cursor, More: len(rows) > limit}
	for _, row := range rows[:min(len(rows), limit)] {
		page.Events = append(page.Events, r.event(row))
		page.NextCursor = strconv.FormatInt(row.Sequence, 10)
	}
	return page, nil
}
