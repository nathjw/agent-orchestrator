package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// WorkflowReceiptTarget authenticates the original account and repository
// for lookup only. The PR may have advanced or closed after publication.
func (p *Provider) WorkflowReceiptTarget(ctx context.Context, url, sha, login string) (ports.SCMPRRef, error) {
	var ref ports.SCMPRRef
	owner, repo, num, err := parsePRURL(url)
	if err != nil || url != "https://github.com/"+owner+"/"+repo+"/pull/"+strconv.Itoa(num) || login == "" || !mergeHeadSHAPattern.MatchString(sha) {
		return ref, errors.New("invalid workflow review target or primary")
	}
	user, err := p.client.doREST(ctx, http.MethodGet, "/user", nil, nil)
	if err != nil {
		return ref, err
	}
	var account struct{ Login string }
	if json.Unmarshal(user.Body, &account) != nil || !strings.EqualFold(account.Login, login) {
		return ref, errors.New("workflow publication identity changed")
	}
	ref = ports.SCMPRRef{URL: url, Repo: ports.SCMRepo{Provider: "github", Host: "github.com", Owner: owner, Name: repo, Repo: owner + "/" + repo}, Number: num, ReviewTargetSHA: sha}
	return ref, nil
}

// WorkflowTarget verifies the provider, repository, current head and
// configured publishing account before reading materials or publishing.
func (p *Provider) WorkflowTarget(ctx context.Context, url, sha, login string) (ports.SCMPRRef, string, error) {
	ref, err := p.WorkflowReceiptTarget(ctx, url, sha, login)
	if err != nil {
		return ports.SCMPRRef{}, "", err
	}
	resp, err := p.client.doREST(ctx, http.MethodGet, repoPath(ref.Repo.Owner, ref.Repo.Name, "pulls", strconv.Itoa(ref.Number)), nil, nil)
	if err != nil {
		return ports.SCMPRRef{}, "", err
	}
	var pr struct {
		Head struct{ SHA string }
		Base struct {
			SHA  string
			Repo struct {
				FullName string `json:"full_name"`
			}
		}
		State string
		Draft bool
		URL   string `json:"html_url"`
	}
	if json.Unmarshal(resp.Body, &pr) != nil || pr.Head.SHA != sha || pr.State != "open" || pr.Draft || pr.URL != url || !mergeHeadSHAPattern.MatchString(pr.Base.SHA) {
		return ports.SCMPRRef{}, "", errors.New("workflow review target changed")
	}
	if !strings.EqualFold(pr.Base.Repo.FullName, ref.Repo.Repo) {
		return ports.SCMPRRef{}, "", errors.New("workflow PR base repository missing or mismatched")
	}
	return ref, pr.Base.SHA, nil
}

type WorkflowComment struct {
	Path    string `json:"path"`
	Body    string `json:"body"`
	Line    int    `json:"line,omitempty"`
	Side    string `json:"side,omitempty"`
	Subject string `json:"subject_type,omitempty"`
}

// ErrWorkflowReviewRefused means the POST was definitively rejected. A
// missing or ambiguous acknowledgement must still be recovered by lookup.
var ErrWorkflowReviewRefused = errors.New("GitHub refused the review")

// The provider gets one review. The internal verdict is never substituted
// for a required GitHub approval.
func (p *Provider) PostWorkflowReview(ctx context.Context, ref ports.SCMPRRef, body string, comments []WorkflowComment) error {
	resp, err := p.client.doREST(ctx, http.MethodPost, repoPath(ref.Repo.Owner, ref.Repo.Name, "pulls", strconv.Itoa(ref.Number), "reviews"), nil, map[string]any{"body": body, "commit_id": ref.ReviewTargetSHA, "event": "COMMENT", "comments": comments})
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusTooManyRequests:
		return fmt.Errorf("%w (HTTP %d). Check the publishing account’s access and rate limits", ErrWorkflowReviewRefused, resp.StatusCode)
	case http.StatusBadRequest, http.StatusMethodNotAllowed, http.StatusConflict, http.StatusGone, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
		return fmt.Errorf("%w (HTTP %d). Check the target, review size, comment paths and support for file-level comments", ErrWorkflowReviewRefused, resp.StatusCode)
	}
	return err
}

// FetchWorkflowReview retrieves only summaries matching this immutable
// submission, together with all threads for receipt verification.
func (p *Provider) FetchWorkflowReview(ctx context.Context, ref ports.SCMPRRef, login, body string) (ports.SCMReviewObservation, error) {
	return p.fetchCompleteReviewThreads(ctx, ref, func(r ports.SCMReviewSummaryObservation) bool {
		return r.TargetSHA == ref.ReviewTargetSHA && strings.EqualFold(r.Author, login) && r.Body == body
	})
}
