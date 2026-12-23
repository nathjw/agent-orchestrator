package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// FetchCompleteReviewThreads follows every thread page for feedback delivery and
// admission. The regular bounded polling API remains available to other callers.
func (p *Provider) FetchCompleteReviewThreads(ctx context.Context, ref ports.SCMPRRef) (ports.SCMReviewObservation, error) {
	return p.fetchCompleteReviewThreads(ctx, ref, nil)
}

func (p *Provider) fetchCompleteReviewThreads(ctx context.Context, ref ports.SCMPRRef, match func(ports.SCMReviewSummaryObservation) bool) (ports.SCMReviewObservation, error) {
	var result ports.SCMReviewObservation
	cursor := ""
	seen := map[string]bool{}
	for {
		threads, reviews, decision, pi, err := p.fetchReviewThreadPageWithComments(ctx, ref, cursor, cursor == "", true, match)
		if err != nil {
			return ports.SCMReviewObservation{}, err
		}
		if cursor == "" {
			result.Decision, result.Reviews = decision, reviews
		}
		result.Threads = append(threads, result.Threads...)
		more, ok := pi["hasPreviousPage"].(bool)
		if !ok {
			return ports.SCMReviewObservation{}, fmt.Errorf("github scm: missing review thread pagination")
		}
		if !more {
			return result, nil
		}
		cursor = str(pi["startCursor"])
		if cursor == "" || seen[cursor] {
			return ports.SCMReviewObservation{}, fmt.Errorf("github scm: incomplete review thread pagination")
		}
		seen[cursor] = true
	}
}

// completeThreadComments includes later replies as well as the root finding.
func (p *Provider) completeThreadComments(ctx context.Context, thread map[string]any) error {
	comments, _ := thread["comments"].(map[string]any)
	page := comments
	all := nodes(comments["nodes"])
	seen := map[string]bool{}
	for {
		pi, _ := page["pageInfo"].(map[string]any)
		more, ok := pi["hasNextPage"].(bool)
		if !ok {
			return fmt.Errorf("github scm: missing review comment pagination")
		}
		if !more {
			// nodes accepts []any, matching the decoded GraphQL representation.
			merged := make([]any, len(all))
			for i := range all {
				merged[i] = all[i]
			}
			comments["nodes"] = merged
			return nil
		}
		cursor := str(pi["endCursor"])
		if cursor == "" || seen[cursor] || str(thread["id"]) == "" {
			return fmt.Errorf("github scm: incomplete review comment pagination")
		}
		seen[cursor] = true
		query := fmt.Sprintf(`query{ node(id:%s){ ... on PullRequestReviewThread { comments(first:100,after:%s){ nodes{ id body url createdAt pullRequestReview{ databaseId } author{ login __typename } } pageInfo{ hasNextPage endCursor } } } } }`, graphQLString(str(thread["id"])), graphQLString(cursor))
		data, err := p.client.doGraphQL(ctx, query, nil)
		if err != nil {
			return err
		}
		node, _ := data["node"].(map[string]any)
		page, _ = node["comments"].(map[string]any)
		all = append(all, nodes(page["nodes"])...)
	}
}

// HasPublishedReview resolves the numeric REST id captured at native submission,
// even after that result leaves the recent GraphQL review-summary window.
func (p *Provider) HasPublishedReview(ctx context.Context, ref ports.SCMPRRef, id string) (bool, error) {
	n, err := strconv.ParseUint(id, 10, 64)
	if err != nil || n == 0 {
		return false, fmt.Errorf("github scm: invalid published review id %q", id)
	}
	response, err := p.client.doREST(ctx, http.MethodGet, repoPath(ref.Repo.Owner, ref.Repo.Name, "pulls", strconv.Itoa(ref.Number), "reviews", strconv.FormatUint(n, 10)), nil, nil)
	if err != nil {
		return false, err
	}
	var review struct {
		CommitID    string `json:"commit_id"`
		ID          uint64 `json:"id"`
		State       string `json:"state"`
		SubmittedAt string `json:"submitted_at"`
	}
	if err := json.Unmarshal(response.Body, &review); err != nil {
		return false, err
	}
	return (ref.ReviewTargetSHA == "" || review.CommitID == ref.ReviewTargetSHA) && review.ID == n && review.SubmittedAt != "" && review.State != "" && !strings.EqualFold(review.State, "PENDING"), nil
}
