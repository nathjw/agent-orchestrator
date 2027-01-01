package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
)

type linearAPI struct{}

func (linearAPI) host() string { return "api.linear.app" }
func (linearAPI) authorize(req *http.Request, token string) {
	req.Header.Set("Authorization", token)
}
func (linearAPI) secondaryLimit([]byte) bool { return false }
func (linearAPI) resource(id string) (string, bool) {
	return id, id == "discover" || domain.ValidLinearID(id)
}
func (linearAPI) describe(string) domain.EventSource {
	spec := domain.EventSource{ID: domain.LinearLabelSource, Permission: "automation.linear.read", DiscoverLinear: true,
		Coverage: "Observed Linear issue history only. Changes grouped, delayed or lost between polls can be missed. No guaranteed delivery or backfill."}
	for _, name := range []string{"labelId", "teamId", "statusId", "priority", "issueId", "issueKey"} {
		typ := "text"
		if name == "priority" {
			typ = "integer"
		}
		spec.Fields = append(spec.Fields, domain.EventField{Name: name, Type: typ, Operators: []string{"equals", "differs"}})
	}
	return spec
}

// SelectLabel binds the stable label ID independently of display names and
// user filters. The provider verifies access on every probe and poll.
func (r *Reader) SelectLabel(id string) automation.EventReader {
	if !r.spec.DiscoverLinear || r.spec.Resource == "discover" || !domain.ValidLinearID(id) {
		return nil
	}
	child := *r
	child.spec.Scope += "." + id
	child.spec.DiscoverLinear = false
	child.spec.LabelID = id
	child.spec.Required = []domain.EventPredicate{{Field: "labelId", Operator: "equals", Value: domain.EventValue{Text: &id}}}
	child.spec.Examples = linearExamples(id)
	return &child
}

type linearObject struct {
	ID, Name string
}
type linearPageInfo struct {
	HasNextPage *bool
	EndCursor   string
}

var linearCursorText = regexp.MustCompile(`^[A-Za-z0-9_./+=:-]{1,512}$`)

func validLinearCursor(cursor, token string) bool {
	return linearCursorText.MatchString(cursor) && !strings.Contains(cursor, token) && !strings.Contains(strings.ToLower(cursor), "lin_api_")
}

func (p linearPageInfo) next(after, token string) (string, error) {
	if p.HasNextPage == nil {
		return "", errRead
	}
	if !*p.HasNextPage {
		return "", nil
	}
	if p.EndCursor == after && after != "" {
		return "", errExpired
	}
	if !validLinearCursor(p.EndCursor, token) {
		return "", errRead
	}
	return p.EndCursor, nil
}

type linearLabel struct {
	ID         string
	IsGroup    *bool
	ArchivedAt json.RawMessage
	Team       json.RawMessage
}

// A null team identifies a workspace label. A missing team must never
// broaden a team label into a workspace label.
func (l linearLabel) owner(id string) (*linearObject, error) {
	var team *linearObject
	var archived *string
	if l.IsGroup == nil || json.Unmarshal(l.Team, &team) != nil || json.Unmarshal(l.ArchivedAt, &archived) != nil ||
		team != nil && !domain.ValidLinearID(team.ID) {
		return nil, errRead
	}
	if l.ID != id || *l.IsGroup || archived != nil {
		return nil, errRevoked
	}
	return team, nil
}

type linearData struct {
	Viewer, Organization linearObject
	Choices              struct {
		Nodes []struct {
			linearObject
			Team *linearObject
		}
		PageInfo linearPageInfo
	}
	IssueLabel linearLabel
	Issues     struct {
		Nodes []linearIssue
		Edges []struct {
			Cursor string
			Node   linearIssue
		}
		PageInfo linearPageInfo
	}
}

// Without Retry-After, use only relevant reset times. Linear can report
// independent windows on every response, including quotas with spare capacity.
// A reset alone is still useful if the remaining count was omitted.
func linearReset(header http.Header, now time.Time) time.Time {
	until := now
	for _, key := range []string{"Requests", "Endpoint-Requests", "Complexity"} {
		prefix := "X-RateLimit-" + key
		if left := header.Get(prefix + "-Remaining"); left != "" && left != "0" {
			continue
		}
		reset, err := strconv.ParseInt(header.Get(prefix+"-Reset"), 10, 64)
		if t := time.UnixMilli(reset); err == nil && t.After(until) && t.Year() <= 9999 {
			until = t
		}
	}
	return until
}

// Partial GraphQL successes never advance a cursor. Classify only provider
// codes, since messages can include credentials, user content or variables.
func (r *Reader) linearErrors(ctx context.Context, resp *http.Response, body []byte) error {
	var result struct {
		Errors []struct {
			Extensions struct{ Code string }
		}
	}
	if json.Unmarshal(body, &result) != nil {
		return errRead
	}
	var failure error
	if resp.StatusCode != http.StatusOK || len(result.Errors) > 0 {
		failure = errRead
	}
	for _, e := range result.Errors {
		switch e.Extensions.Code {
		case "RATELIMITED", "RATE_LIMITED":
			return r.budget.backoff(ctx, resp, r.clock())
		case "FORBIDDEN", "UNAUTHENTICATED", "AUTHENTICATION_ERROR", "AUTHENTICATION_REQUIRED", "ENTITY_NOT_FOUND":
			failure = errRevoked
		case "INVALID_CURSOR", "CURSOR_EXPIRED":
			failure = errExpired
		}
	}
	return failure
}

// Only fixed query documents and a host credential can reach this endpoint.
func (r *Reader) linearQuery(ctx context.Context, token, query string, variables map[string]any) (linearData, error) {
	var empty linearData
	body, err := json.Marshal(map[string]any{"query": query, "variables": variables})
	if err != nil {
		return empty, errRead
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+r.adapter.host()+"/graphql", bytes.NewReader(body))
	if err != nil {
		return empty, errRead
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.request(ctx, req, token)
	if err != nil {
		return empty, err
	}
	if err := r.checkCredential(ctx, token); err != nil {
		return empty, err
	}
	var result struct{ Data linearData }
	if json.Unmarshal(resp.data, &result) != nil {
		return empty, errRead
	}
	data := result.Data
	if data.Viewer.ID != r.account || !domain.ValidLinearID(data.Organization.ID) ||
		data.Organization.ID != r.spec.Resource && !(r.spec.Resource == "discover" && query == linearWorkspaceQuery) {
		return empty, errRevoked
	}
	return data, nil
}

const linearWorkspaceQuery = `query LinearWorkspace { viewer { id } organization { id name } }`

const linearCatalogStart = `query LinearCatalog($after: String) {
    viewer { id }
    organization { id name }
    choices: `
const linearCatalogEnd = `
        pageInfo { hasNextPage endCursor }
    }
}`

var linearCatalog = map[string]string{
	"workspace": linearWorkspaceQuery,
	"teams":     linearCatalogStart + `teams(first: 50, after: $after) { nodes { id name }` + linearCatalogEnd,
	"labels":    linearCatalogStart + `issueLabels(first: 50, after: $after, filter: {isGroup: {eq: false}}) { nodes { id name team { id } }` + linearCatalogEnd,
	"statuses":  linearCatalogStart + `workflowStates(first: 50, after: $after) { nodes { id name team { id } }` + linearCatalogEnd,
}

func linearName(name, token string) string {
	if strings.Contains(strings.ToLower(name), "lin_api_") {
		return "[redacted]"
	}
	return publicText(name, token)
}

func (r *Reader) DiscoverLinear(ctx context.Context, kind, after string) (domain.LinearDiscovery, error) {
	var empty domain.LinearDiscovery
	query, ok := linearCatalog[kind]
	if !r.spec.DiscoverLinear || !ok || r.spec.Resource == "discover" && kind != "workspace" || after != "" && (kind == "workspace" || !linearCursorText.MatchString(after)) {
		return empty, errRead
	}
	token, err := r.tokens.Token(ctx)
	if err != nil || token == "" {
		return empty, errRevoked
	}
	vars := map[string]any{}
	if after != "" {
		vars["after"] = after
	}
	data, err := r.linearQuery(ctx, token, query, vars)
	if err != nil {
		return empty, err
	}
	if data.Organization.Name == "" {
		return empty, errRead
	}
	out := domain.LinearDiscovery{WorkspaceID: data.Organization.ID, WorkspaceName: linearName(data.Organization.Name, token)}
	if kind == "workspace" {
		return out, nil
	}
	if data.Choices.Nodes == nil || len(data.Choices.Nodes) > 50 {
		return empty, errRead
	}
	next, err := data.Choices.PageInfo.next(after, token)
	if err != nil {
		return empty, err
	}
	out.NextCursor = next
	for _, row := range data.Choices.Nodes {
		if !domain.ValidLinearID(row.ID) || row.Name == "" || kind == "statuses" && row.Team == nil {
			return empty, errRead
		}
		choice := domain.LinearChoice{ID: row.ID, Name: linearName(row.Name, token)}
		if row.Team != nil {
			if !domain.ValidLinearID(row.Team.ID) {
				return empty, errRead
			}
			choice.TeamID = row.Team.ID
		}
		if kind == "labels" {
			choice.Scope = r.spec.Scope + "." + row.ID
		}
		out.Choices = append(out.Choices, choice)
	}
	return out, nil
}
