package providers

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Linear has per-issue history, not a workspace history connection. Query
// changed issues regardless of current membership so a subsequent removal
// cannot hide a recorded addition. Keep the outer order independent of edits.
const linearIdentity = `
    viewer { id }
    organization { id }
    issueLabel(id: $label) { id isGroup archivedAt team { id } }
`
const linearIssueFields = `
    id identifier updatedAt team { id } state { id } priority
    history(first: $changes, after: $history, orderBy: createdAt, includeArchived: true) {
        nodes { id createdAt addedLabelIds fromTeamId }
        pageInfo { hasNextPage endCursor }
    }
`
const linearIssuesQuery = `query LinearIssues($label: String!, $filter: IssueFilter!, $first: Int!, $after: String, $changes: Int!, $history: String) {` + linearIdentity + `
    issues(first: $first, after: $after, filter: $filter, orderBy: createdAt, includeArchived: true) {
        edges { cursor node {` + linearIssueFields + `} }
        pageInfo { hasNextPage endCursor }
    }
}`

// issue(id:) fails the query if access to that issue disappears. An exact
// ID filter can return an empty list alongside the verified workspace and label.
const linearHistoryQuery = `query LinearHistory($label: String!, $issue: ID!, $changes: Int!, $history: String!) {` + linearIdentity + `
    issues(first: 1, filter: {id: {eq: $issue}}, includeArchived: true) {
        nodes {` + linearIssueFields + `}
    }
}`

type linearIssue struct {
	ID, Identifier string
	UpdatedAt      time.Time
	Team, State    linearObject
	Priority       *int64
	History        struct {
		Nodes []struct {
			ID            string
			CreatedAt     time.Time
			AddedLabelIDs json.RawMessage
			FromTeamID    json.RawMessage
		}
		PageInfo linearPageInfo
	}
}

// At most one nested continuation is needed. After points past the last
// issue started, even if the rest of that outer page must be fetched again.
type linearPosition struct {
	High, Through         time.Time
	Pages, Restarts       int
	After, Issue, History string
	Updated               time.Time
}

var linearIssueKey = regexp.MustCompile(`^[A-Z0-9]{1,32}-[1-9][0-9]{0,18}$`)

func (r *Reader) pollLinear(ctx context.Context, raw string, limit int) (domain.EventPage, error) {
	var empty domain.EventPage
	if r.spec.LabelID == "" || limit < 1 {
		return empty, errRead
	}
	now := r.clock().UTC()
	pos := linearPosition{High: now}
	if raw != "" {
		if json.Unmarshal([]byte(raw), &pos) != nil || pos.High.Before(now.Add(-history)) || pos.High.After(now) || pos.Pages < 0 || pos.Pages >= maxPages ||
			pos.Pages > 0 && (pos.Through.Before(pos.High) || pos.Through.After(now)) ||
			(pos.Issue != "") != (pos.History != "") || pos.Issue != "" && (!domain.ValidLinearID(pos.Issue) || pos.Updated.IsZero()) {
			return empty, errExpired
		}
	}
	if pos.Pages == 0 {
		pos.Through = now
	}
	token, err := r.tokens.Token(ctx)
	if err != nil || token == "" {
		return empty, errRevoked
	}
	since := pos.High.Add(-overlap)
	page := domain.EventPage{FrozenCutoff: true, RetainSince: since}
	size := min(limit, 5)
	vars := map[string]any{"label": r.spec.LabelID, "changes": size}
	query := linearIssuesQuery
	if pos.Issue == "" {
		vars["first"] = limit / size
		vars["filter"] = map[string]any{"updatedAt": map[string]string{"gte": since.Format(time.RFC3339Nano)}}
		if pos.After != "" {
			vars["after"] = pos.After
		}
	} else {
		query = linearHistoryQuery
		size = limit
		vars["changes"], vars["issue"], vars["history"] = size, pos.Issue, pos.History
	}
	data, err := r.linearQuery(ctx, token, query, vars)
	if err != nil {
		return empty, err
	}
	label := data.IssueLabel
	owner, err := label.owner(r.spec.LabelID)
	if err != nil {
		return empty, err
	}
	pos.Pages++
	if pos.Issue != "" {
		nodes := data.Issues.Nodes
		if nodes == nil || len(nodes) > 1 {
			return empty, errRead
		}
		if len(nodes) == 1 && nodes[0].ID != pos.Issue {
			return empty, errExpired
		}
		if len(nodes) == 0 || !nodes[0].UpdatedAt.Equal(pos.Updated) {
			// The issue disappeared or changed. Its outer cursor may now be
			// invalid, so replay the frozen sweep with journal deduplication.
			if pos.Restarts >= 3 {
				return empty, errExpired
			}
			pos = linearPosition{High: pos.High, Through: pos.Through, Pages: pos.Pages, Restarts: pos.Restarts + 1}
			page.More = true
		} else {
			if err := pos.collect(nodes[0], label.ID, owner, token, size, &page); err != nil {
				return empty, err
			}
			page.More = pos.History != "" || pos.After != ""
		}
	} else {
		edges := data.Issues.Edges
		if edges == nil || len(edges) > limit/size {
			return empty, errRead
		}
		next, err := data.Issues.PageInfo.next(pos.After, token)
		if err != nil {
			return empty, err
		}
		if next != "" && (len(edges) == 0 || edges[len(edges)-1].Cursor != next) {
			return empty, errRead
		}
		for i, edge := range edges {
			if err := pos.collect(edge.Node, label.ID, owner, token, size, &page); err != nil {
				return empty, err
			}
			if pos.History != "" {
				if i+1 < len(edges) {
					if !validLinearCursor(edge.Cursor, token) || edge.Cursor == pos.After {
						return empty, errExpired
					}
					next = edge.Cursor
				}
				break
			}
		}
		pos.After = next
		page.More = pos.History != "" || pos.After != ""
	}
	if !page.More {
		pos = linearPosition{High: pos.Through}
		page.RetainSince = pos.High.Add(-overlap)
	}
	cursor, err := json.Marshal(pos)
	if err != nil {
		return empty, errRead
	}
	page.NextCursor = string(cursor)
	return page, nil
}

func (p *linearPosition) collect(issue linearIssue, label string, owner *linearObject, token string, size int, page *domain.EventPage) error {
	if !domain.ValidLinearID(issue.ID) || !linearIssueKey.MatchString(issue.Identifier) || strings.Contains(issue.Identifier, token) ||
		!domain.ValidLinearID(issue.Team.ID) || !domain.ValidLinearID(issue.State.ID) || issue.Priority == nil || *issue.Priority < 0 || *issue.Priority > 4 ||
		issue.UpdatedAt.IsZero() || issue.History.Nodes == nil || len(issue.History.Nodes) > size {
		return errRead
	}
	next, err := issue.History.PageInfo.next(p.History, token)
	if err != nil {
		return err
	}
	p.Issue, p.History, p.Updated = "", "", time.Time{}
	if owner != nil && owner.ID != issue.Team.ID {
		return nil
	}
	var previous time.Time
	for _, row := range issue.History.Nodes {
		if !domain.ValidLinearID(row.ID) || row.CreatedAt.IsZero() || !previous.IsZero() && row.CreatedAt.After(previous) {
			return errRead
		}
		previous = row.CreatedAt
		if row.CreatedAt.Before(page.RetainSince) {
			return nil
		}
		// Both fields are nullable. Missing properties indicate a partial
		// response, whereas explicit null means no recorded change.
		var added []string
		var fromTeam *string
		if json.Unmarshal(row.AddedLabelIDs, &added) != nil || json.Unmarshal(row.FromTeamID, &fromTeam) != nil || fromTeam != nil && !domain.ValidLinearID(*fromTeam) {
			return errRead
		}
		for _, id := range added {
			if !domain.ValidLinearID(id) {
				return errRead
			}
		}
		if !row.CreatedAt.After(p.Through) && slices.Contains(added, label) {
			page.Events = append(page.Events, issue.event(row.ID, label, row.CreatedAt))
		}
		// Older history belongs to a different team. Never relabel it
		// with the current team, status, or human-readable issue key.
		if fromTeam != nil {
			return nil
		}
	}
	if next != "" {
		if len(issue.History.Nodes) == 0 {
			return errExpired
		}
		p.Issue, p.History, p.Updated = issue.ID, next, issue.UpdatedAt
	}
	return nil
}

func (i linearIssue) event(change, label string, at time.Time) domain.SourceEvent {
	return domain.SourceEvent{ID: i.ID + "/" + change, OccurredAt: at.UTC(), Fields: map[string]domain.EventValue{
		"issueId": {Text: &i.ID}, "issueKey": {Text: &i.Identifier}, "labelId": {Text: &label},
		"teamId": {Text: &i.Team.ID}, "statusId": {Text: &i.State.ID}, "priority": {Integer: i.Priority},
	}}
}

func linearExamples(label string) []domain.SourceEvent {
	issue := linearIssue{
		ID: "11111111-1111-4111-8111-111111111111", Identifier: "ENG-42",
		Team:     linearObject{ID: "22222222-2222-4222-8222-222222222222"},
		State:    linearObject{ID: "33333333-3333-4333-8333-333333333333"},
		Priority: new(int64(2)),
	}
	return []domain.SourceEvent{issue.event("44444444-4444-4444-8444-444444444444", label, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))}
}
