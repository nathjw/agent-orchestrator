package automations

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// AOMerges consumes only the durable response journal. Neither provider
// discovery nor ordinary merged PR observations are an event source.
type AOMerges struct {
	Scope string
	Store interface {
		AOMergeHead(context.Context, string) (int64, error)
		AOMergeEvents(context.Context, string, int64, int64) ([]domain.AOMergeEvent, error)
	}
}

func (r AOMerges) Describe() domain.EventSource {
	spec := domain.EventSource{
		ID: domain.AOMergeSource, Scope: r.Scope, Permission: "automation.pr-merges.read", ExcludeAutomationOrigin: true,
		Coverage: "Only provider-confirmed merges performed through AO qualify.",
		Required: []domain.EventPredicate{
			{Field: "repository", Operator: "equals", Value: domain.EventValue{Text: &r.Scope}},
			{Field: "attribution", Operator: "equals", Value: domain.EventValue{Text: new("ao")}},
			{Field: "automationOrigin", Operator: "equals", Value: domain.EventValue{Boolean: new(false)}},
		},
	}
	for _, name := range []string{"targetBranch", "repository", "prNumber", "mergeCommit", "prLink", "title", "action", "stackLayer", "attribution", "automationOrigin"} {
		typ := "text"
		switch name {
		case "prNumber", "stackLayer":
			typ = "integer"
		case "automationOrigin":
			typ = "boolean"
		}
		spec.Fields = append(spec.Fields, domain.EventField{Name: name, Type: typ, Operators: []string{"equals", "differs"}})
	}
	for i, n := range []int64{431, 430, 428, 433} {
		row := domain.AOMergeEvent{OccurredAt: time.Unix(1, 0).UTC(), Commit: strings.Repeat(strconv.Itoa(i+1), 40)}
		row.Number, row.Branch, row.Action = n, "main", "direct"
		if i == 2 {
			row.Action, row.Layer, row.Branch = "stack", 2, "release"
		}
		if i == 3 {
			row.Commit, row.ActionID = "", n
		}
		e := r.event(row)
		if i == 1 {
			e.Fields["attribution"] = domain.EventValue{Text: new("external")}
			delete(e.Fields, "prLink")
		}
		spec.Examples = append(spec.Examples, e)
	}
	return spec
}

func (r AOMerges) event(row domain.AOMergeEvent) domain.SourceEvent {
	fields := map[string]domain.EventValue{
		"repository": {Text: &r.Scope}, "prNumber": {Integer: &row.Number}, "targetBranch": {Text: &row.Branch},
		"action": {Text: &row.Action}, "automationOrigin": {Boolean: &row.AutomationOrigin},
	}
	if row.Layer > 0 {
		fields["stackLayer"] = domain.EventValue{Integer: &row.Layer}
	}
	if row.Title != "" {
		fields["title"] = domain.EventValue{Text: &row.Title}
	}
	identity := "unknown:" + strconv.FormatInt(row.ActionID, 10)
	attribution := "unknown"
	if domain.ValidMergeCommit(row.Commit) {
		attribution = "ao"
		identity = strconv.FormatInt(row.Number, 10) + ":" + row.Commit
		fields["mergeCommit"] = domain.EventValue{Text: &row.Commit}
		fields["prLink"] = domain.EventValue{Text: new(domain.MergePRLink(r.Scope, row.Number))}
	}
	fields["attribution"] = domain.EventValue{Text: &attribution}
	return domain.SourceEvent{ID: identity, Sequence: row.Confirmation, OccurredAt: row.OccurredAt, Fields: fields, BranchDigest: row.BranchDigest}
}

func (r AOMerges) Poll(ctx context.Context, cursor string, limit int) (domain.EventPage, error) {
	if cursor == "" {
		head, err := r.Store.AOMergeHead(ctx, r.Scope)
		return domain.EventPage{NextCursor: strconv.FormatInt(head, 10)}, err
	}
	after, err := strconv.ParseInt(cursor, 10, 64)
	if err != nil {
		return domain.EventPage{}, err
	}
	rows, err := r.Store.AOMergeEvents(ctx, r.Scope, after, int64(limit)+1)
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
