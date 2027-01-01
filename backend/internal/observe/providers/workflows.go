package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/scm/github"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecyclelog"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
)

type githubActions struct{ githubAPI }

func (githubActions) describe(resource string) domain.EventSource {
	spec := domain.EventSource{ID: domain.WorkflowRunSource, Permission: "automation.github-actions.read", DiscoverWorkflows: true, Examples: workflowExamples(resource, 1)}
	for _, name := range []string{"workflowId", "runId", "attempt", "conclusion", "branch", "event", "headSha", "runLink", "createdAt", "startedAt", "updatedAt"} {
		typ := "text"
		if name == "attempt" {
			typ = "integer"
		}
		spec.Fields = append(spec.Fields, domain.EventField{Name: name, Type: typ, Operators: []string{"equals", "differs"}})
	}
	return spec
}

// SelectWorkflow reconstructs a subscription after restart without storing
// credentials, display names or paths, or doing I/O during source lookup.
func (r *Reader) SelectWorkflow(id string) automation.EventReader {
	n, err := strconv.ParseInt(id, 10, 64)
	if !r.spec.DiscoverWorkflows || err != nil || n <= 0 || strconv.FormatInt(n, 10) != id {
		return nil
	}
	child := *r
	child.spec.Scope += "." + id
	child.spec.DiscoverWorkflows = false
	child.spec.WorkflowID = id
	child.spec.Required = []domain.EventPredicate{{Field: "workflowId", Operator: "equals", Value: domain.EventValue{Text: &id}}}
	child.spec.Examples = workflowExamples(r.spec.Resource, n)
	return &child
}

var githubToken = regexp.MustCompile("(?i)(github_pat_|gh[pousr]_)[a-z0-9_]+")

func publicText(value, token string) string {
	if len(value) > 512 || strings.IndexFunc(value, unicode.IsControl) >= 0 || strings.Contains(value, token) || githubToken.MatchString(value) {
		return "[redacted]"
	}
	return lifecyclelog.Scrub(value, "", 0)
}

// DiscoverWorkflows verifies the configured repository with this credential
// only. A token may see more repositories than the host allows clients to use.
func (r *Reader) DiscoverWorkflows(ctx context.Context, kind string, page int) (domain.WorkflowDiscovery, error) {
	var empty domain.WorkflowDiscovery
	if !r.spec.DiscoverWorkflows || page < 1 || page > maxPages {
		return empty, errRead
	}
	token, err := r.credential(ctx)
	if err != nil {
		return empty, err
	}
	var out domain.WorkflowDiscovery
	switch kind {
	case "repositories":
		out, err = r.repositoriesPage(ctx, token, page)
	case "workflows":
		out, err = r.workflowsPage(ctx, token, page)
	default:
		return empty, errRead
	}
	if err != nil {
		return empty, err
	}
	if out.NextPage > maxPages {
		return empty, errExpired
	}
	if err := r.checkCredential(ctx, token); err != nil {
		return empty, err
	}
	return out, nil
}

const discoveryPageSize = 100

func (r *Reader) repositoriesPage(ctx context.Context, token string, page int) (domain.WorkflowDiscovery, error) {
	var out domain.WorkflowDiscovery
	path := fmt.Sprintf("/user/repos?sort=full_name&direction=asc&per_page=%d&page=%d", discoveryPageSize, page)
	body, err := r.get(ctx, path, token)
	if err != nil {
		return out, err
	}
	var rows []json.RawMessage
	if json.Unmarshal(body.data, &rows) != nil || rows == nil || len(rows) > discoveryPageSize {
		return out, errRead
	}
	for _, row := range rows {
		repo, err := github.DecodeRepository(row)
		if err != nil || repo.ID <= 0 {
			return domain.WorkflowDiscovery{}, errRead
		}
		name := strings.ToLower(repo.FullName)
		if scope, ok := r.repositories[name]; ok {
			out.Repositories = append(out.Repositories, domain.WorkflowRepository{ID: strconv.FormatInt(repo.ID, 10), Name: name, Scope: scope})
		}
	}
	if body.more || len(rows) == discoveryPageSize {
		out.NextPage = page + 1
	}
	return out, nil
}

func (r *Reader) workflowsPage(ctx context.Context, token string, page int) (domain.WorkflowDiscovery, error) {
	var empty domain.WorkflowDiscovery
	path := "/repos/" + r.spec.Resource
	body, err := r.get(ctx, path, token)
	if err != nil {
		return empty, err
	}
	repo, err := github.DecodeRepository(body.data)
	if err != nil || repo.ID <= 0 || !strings.EqualFold(repo.FullName, r.spec.Resource) {
		return empty, errRead
	}
	const size = discoveryPageSize
	body, err = r.get(ctx, fmt.Sprintf("%s/actions/workflows?per_page=%d&page=%d", path, size, page), token)
	if err != nil {
		return empty, err
	}
	var result struct {
		Total     int `json:"total_count"`
		Workflows []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
			Path string `json:"path"`
		} `json:"workflows"`
	}
	if json.Unmarshal(body.data, &result) != nil || result.Workflows == nil || len(result.Workflows) > size {
		return empty, errRead
	}
	out := domain.WorkflowDiscovery{Repository: r.spec.Resource, RepositoryID: strconv.FormatInt(repo.ID, 10)}
	for _, wf := range result.Workflows {
		if wf.ID <= 0 || wf.Name == "" || wf.Path == "" {
			return empty, errRead
		}
		id := strconv.FormatInt(wf.ID, 10)
		out.Workflows = append(out.Workflows, domain.WorkflowChoice{ID: id, Name: publicText(wf.Name, token), Path: publicText(wf.Path, token), Scope: r.spec.Scope + "." + id})
	}
	if body.more || result.Total > page*size || len(result.Workflows) == size && result.Total == 0 {
		out.NextPage = page + 1
	}
	return out, nil
}
