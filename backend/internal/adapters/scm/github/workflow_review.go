package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// workflowClient binds one operation to the exact credential checked by
// /user. Neither the lifetime identity cache, CLI cache nor a previous
// conditional GET can supply evidence for this request.
func (p *Provider) workflowClient(ctx context.Context) (*Client, domain.WorkflowPublisher, error) {
	var user domain.WorkflowPublisher
	c := p.client
	if c.tokens == nil {
		return nil, user, domain.ErrPublisherUnavailable
	}
	c.invalidateToken()
	token, err := c.tokens.Token(ctx)
	if err != nil || strings.TrimSpace(token) == "" {
		return nil, user, domain.ErrPublisherUnavailable
	}
	scoped := NewClient(ClientOptions{Token: StaticTokenSource(token), HTTPClient: c.http, RESTBase: c.restBase, GraphQLURL: c.graphqlURL, UserAgent: c.userAgent})
	resp, err := scoped.doRESTWithETag(ctx, "/user", nil, "")
	if err != nil || json.Unmarshal(resp.Body, &user) != nil || !user.Approved() || strings.TrimSpace(user.Login) != user.Login {
		return nil, domain.WorkflowPublisher{}, domain.ErrPublisherUnavailable
	}
	return scoped, user, nil
}

func (p *Provider) WorkflowPublisher(ctx context.Context) (domain.WorkflowPublisher, error) {
	_, user, err := p.workflowClient(ctx)
	return user, err
}

// WorkflowReceiptTarget authenticates the original account and repository
// for lookup only. The PR may have advanced or closed after publication.
func (p *Provider) WorkflowReceiptTarget(ctx context.Context, url, sha string, publisher domain.WorkflowPublisher) (ports.SCMPRRef, error) {
	var ref ports.SCMPRRef
	owner, repo, num, err := parsePRURL(url)
	if err != nil || url != "https://github.com/"+owner+"/"+repo+"/pull/"+strconv.Itoa(num) || !publisher.Approved() || !mergeHeadSHAPattern.MatchString(sha) {
		return ref, errors.New("invalid workflow review target or publisher")
	}
	user, err := p.WorkflowPublisher(ctx)
	if err != nil {
		return ref, err
	}
	if err = publisher.Check(user); err != nil {
		return ref, err
	}
	ref = ports.SCMPRRef{URL: url, Repo: ports.SCMRepo{Provider: "github", Host: "github.com", Owner: owner, Name: repo, Repo: owner + "/" + repo}, Number: num, ReviewTargetSHA: sha}
	return ref, nil
}

// WorkflowTarget verifies the provider, repository, current head and
// approved publishing account before reading materials or publishing.
func (p *Provider) WorkflowTarget(ctx context.Context, url, sha string, publisher domain.WorkflowPublisher) (ports.SCMPRRef, string, error) {
	ref, err := p.WorkflowReceiptTarget(ctx, url, sha, publisher)
	if err != nil {
		return ports.SCMPRRef{}, "", err
	}
	resp, err := p.client.doREST(ctx, http.MethodGet, repoPath(ref.Repo.Owner, ref.Repo.Name, "pulls", strconv.Itoa(ref.Number)), nil, nil)
	if err != nil {
		return ports.SCMPRRef{}, "", workflowReadError(err)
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
func (p *Provider) PostWorkflowReview(ctx context.Context, ref ports.SCMPRRef, publisher domain.WorkflowPublisher, body string, comments []WorkflowComment, authorize func() error) error {
	client, user, err := p.workflowClient(ctx)
	if err != nil {
		return err
	}
	if err = publisher.Check(user); err != nil {
		return err
	}
	// The account probe can take time. Recheck local consent and the
	// reservation after it returns, using the same scoped credential below.
	if err = authorize(); err != nil {
		return err
	}
	resp, err := client.doREST(ctx, http.MethodPost, repoPath(ref.Repo.Owner, ref.Repo.Name, "pulls", strconv.Itoa(ref.Number), "reviews"), nil, map[string]any{"body": body, "commit_id": ref.ReviewTargetSHA, "event": "COMMENT", "comments": comments})
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusTooManyRequests:
		return fmt.Errorf("%w (HTTP %d). Check the publishing account’s access and rate limits", ErrWorkflowReviewRefused, resp.StatusCode)
	case http.StatusBadRequest, http.StatusMethodNotAllowed, http.StatusConflict, http.StatusGone, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
		return fmt.Errorf("%w (HTTP %d). Check the target, review size, comment paths and support for file-level comments", ErrWorkflowReviewRefused, resp.StatusCode)
	}
	if err != nil {
		return errors.New("GitHub review acknowledgement uncertain. Recheck the original receipt")
	}
	return nil
}

// FetchWorkflowReview retrieves only summaries matching this immutable
// submission, together with all threads for receipt verification.
func (p *Provider) FetchWorkflowReview(ctx context.Context, ref ports.SCMPRRef, login, body string) (ports.SCMReviewObservation, error) {
	v, err := p.fetchCompleteReviewThreads(ctx, ref, func(r ports.SCMReviewSummaryObservation) bool {
		return r.State == string(domain.ReviewNone) && strings.HasPrefix(r.URL, ref.URL+"#pullrequestreview-") && r.TargetSHA == ref.ReviewTargetSHA && strings.EqualFold(r.Author, login) && r.Body == body
	})
	if err != nil {
		return ports.SCMReviewObservation{}, workflowReadError(err)
	}
	return v, nil
}

// Provider responses and token-source errors can include private details.
// Only expose actionable, fixed diagnostics to the workflow journal.
func workflowReadError(err error) error {
	if errors.Is(err, ErrAuthFailed) {
		return domain.ErrPublisherUnavailable
	}
	return errors.New("GitHub review data unavailable. Check access to the original PR and retry")
}
