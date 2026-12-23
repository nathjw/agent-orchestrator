package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// WorkflowTarget verifies the provider, repository, current head and
// configured publishing account before reading materials or publishing.
func (p *Provider) WorkflowTarget(ctx context.Context, url, sha, login string) (ports.SCMPRRef, string, error) {
	var ref ports.SCMPRRef
	owner, repo, num, err := parsePRURL(url)
	if err != nil || url != "https://github.com/"+owner+"/"+repo+"/pull/"+strconv.Itoa(num) || login == "" || !mergeHeadSHAPattern.MatchString(sha) {
		return ref, "", errors.New("invalid workflow review target or primary")
	}
	user, err := p.client.doREST(ctx, http.MethodGet, "/user", nil, nil)
	if err != nil {
		return ref, "", err
	}
	var account struct{ Login string }
	if json.Unmarshal(user.Body, &account) != nil || !strings.EqualFold(account.Login, login) {
		return ref, "", errors.New("workflow publication identity changed")
	}
	resp, err := p.client.doREST(ctx, http.MethodGet, repoPath(owner, repo, "pulls", strconv.Itoa(num)), nil, nil)
	if err != nil {
		return ref, "", err
	}
	var pr struct {
		Head, Base struct{ SHA string }
		State      string
		Draft      bool
		URL        string `json:"html_url"`
	}
	if json.Unmarshal(resp.Body, &pr) != nil || pr.Head.SHA != sha || pr.State != "open" || pr.Draft || pr.URL != url || !mergeHeadSHAPattern.MatchString(pr.Base.SHA) {
		return ref, "", errors.New("workflow review target changed")
	}
	ref = ports.SCMPRRef{URL: url, Repo: ports.SCMRepo{Provider: "github", Host: "github.com", Owner: owner, Name: repo, Repo: owner + "/" + repo}, Number: num, ReviewTargetSHA: sha}
	return ref, pr.Base.SHA, nil
}

type WorkflowComment struct {
	Path    string `json:"path"`
	Body    string `json:"body"`
	Line    int    `json:"line,omitempty"`
	Side    string `json:"side,omitempty"`
	Subject string `json:"subject_type,omitempty"`
}

// The provider gets one review. The internal verdict is never substituted
// for a required GitHub approval.
func (p *Provider) PostWorkflowReview(ctx context.Context, ref ports.SCMPRRef, body string, comments []WorkflowComment) error {
	_, err := p.client.doREST(ctx, http.MethodPost, repoPath(ref.Repo.Owner, ref.Repo.Name, "pulls", strconv.Itoa(ref.Number), "reviews"), nil, map[string]any{"body": body, "commit_id": ref.ReviewTargetSHA, "event": "COMMENT", "comments": comments})
	return err
}
