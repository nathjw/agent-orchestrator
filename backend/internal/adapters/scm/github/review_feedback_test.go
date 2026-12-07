package github

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func feedbackRef() ports.SCMPRRef {
	return ports.SCMPRRef{Repo: ports.SCMRepo{Provider: "github", Owner: "o", Name: "r", Repo: "o/r"}, Number: 76}
}

func feedbackThread(id int, resolved bool) map[string]any {
	return map[string]any{
		"id": fmt.Sprintf("PRRT_%d", id), "isResolved": resolved, "path": "main.go", "line": 1,
		"comments": map[string]any{"nodes": []any{map[string]any{
			"id": fmt.Sprintf("PRRC_%d", id), "body": "required finding", "author": map[string]any{"login": "reviewer"},
		}}, "pageInfo": map[string]any{"hasNextPage": false}},
	}
}

func TestCompleteReviewThreadsFollowsResolvedHistory(t *testing.T) {
	for _, total := range []int{51, 101} {
		t.Run(fmt.Sprint(total), func(t *testing.T) {
			fake := newFakeGH(t)
			remaining := total
			fake.on(http.MethodPost, "/graphql", func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Query string `json:"query"`
				}
				_ = json.NewDecoder(r.Body).Decode(&request)
				call := fake.callsTo(http.MethodPost, "/graphql")
				if call > 1 && !strings.Contains(request.Query, fmt.Sprintf(`before:"page-%d"`, call-1)) {
					t.Fatalf("missing pagination cursor: %s", request.Query)
				}
				var threads []any
				for n := min(50, remaining); n > 0; n-- {
					threads = append(threads, feedbackThread(remaining, true))
					remaining--
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"repo": map[string]any{"pullRequest": map[string]any{
					"reviewDecision": "APPROVED",
					"reviewThreads":  map[string]any{"nodes": threads, "pageInfo": map[string]any{"hasPreviousPage": remaining > 0, "startCursor": fmt.Sprintf("page-%d", call)}},
				}}}})
			})
			p := newProviderForTest(t, fake)
			result, err := p.FetchCompleteReviewThreads(t.Context(), feedbackRef())
			if err != nil || result.Partial || len(result.Threads) != total || fake.callsTo(http.MethodPost, "/graphql") != (total+49)/50 {
				t.Fatalf("complete history: threads=%d partial=%v err=%v", len(result.Threads), result.Partial, err)
			}
		})
	}
}

func TestBoundedReviewThreadsExhaustedSecondPageIsComplete(t *testing.T) {
	fake := newFakeGH(t)
	fake.on(http.MethodPost, "/graphql", func(w http.ResponseWriter, r *http.Request) {
		call := fake.callsTo(http.MethodPost, "/graphql")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"repo": map[string]any{"pullRequest": map[string]any{
			"reviewThreads": map[string]any{"nodes": []any{feedbackThread(call, false)}, "pageInfo": map[string]any{"hasPreviousPage": call == 1, "startCursor": "first"}},
		}}}})
	})
	result, err := newProviderForTest(t, fake).FetchReviewThreads(t.Context(), feedbackRef())
	if err != nil || result.Partial || len(result.Threads) != 2 {
		t.Fatalf("exhausted history still partial: %+v %v", result, err)
	}
}

func TestCompleteReviewThreadsFailsClosedOnIncompletePagination(t *testing.T) {
	for _, kind := range []string{"missing", "repeated", "failed page"} {
		t.Run(kind, func(t *testing.T) {
			fake := newFakeGH(t)
			fake.on(http.MethodPost, "/graphql", func(w http.ResponseWriter, r *http.Request) {
				call := fake.callsTo(http.MethodPost, "/graphql")
				if kind == "failed page" && call > 1 {
					http.Error(w, `{"message":"unavailable"}`, http.StatusForbidden)
					return
				}
				cursor := "same"
				if kind == "missing" {
					cursor = ""
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"repo": map[string]any{"pullRequest": map[string]any{
					"reviewThreads": map[string]any{"nodes": []any{feedbackThread(call, true)}, "pageInfo": map[string]any{"hasPreviousPage": true, "startCursor": cursor}},
				}}}})
			})
			if _, err := newProviderForTest(t, fake).FetchCompleteReviewThreads(t.Context(), feedbackRef()); err == nil {
				t.Fatal("incomplete pagination was treated as complete")
			}
		})
	}
}

func TestCompleteReviewThreadsIncludesLaterReplies(t *testing.T) {
	fake := newFakeGH(t)
	fake.on(http.MethodPost, "/graphql", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if fake.callsTo(http.MethodPost, "/graphql") == 1 {
			thread := feedbackThread(1, false)
			thread["comments"].(map[string]any)["pageInfo"] = map[string]any{"hasNextPage": true, "endCursor": "reply-page"}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"repo": map[string]any{"pullRequest": map[string]any{
				"reviewThreads": map[string]any{"nodes": []any{thread}, "pageInfo": map[string]any{"hasPreviousPage": false}},
			}}}})
			return
		}
		if !strings.Contains(string(body), "reply-page") || !strings.Contains(string(body), "PullRequestReviewThread") {
			t.Fatalf("missing comment cursor query: %s", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"node": map[string]any{"comments": map[string]any{
			"nodes": []any{map[string]any{"id": "PRRC_reply", "body": "additional feedback"}}, "pageInfo": map[string]any{"hasNextPage": false},
		}}}})
	})
	result, err := newProviderForTest(t, fake).FetchCompleteReviewThreads(t.Context(), feedbackRef())
	if err != nil || len(result.Threads) != 1 || len(result.Threads[0].Comments) != 2 || result.Threads[0].Comments[1].Body != "additional feedback" {
		t.Fatalf("later reply lost: %+v %v", result, err)
	}
}

func TestPublishedReviewLookupOutsideSummaryWindow(t *testing.T) {
	for _, state := range []string{"CHANGES_REQUESTED", "DISMISSED", "PENDING"} {
		t.Run(state, func(t *testing.T) {
			fake := newFakeGH(t)
			fake.on(http.MethodGet, "/repos/o/r/pulls/76/reviews/6102896316", func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{"id": 6102896316, "node_id": "PRR_kwDOV2jm3c8AAAABa8MvnA", "state": state, "submitted_at": "2026-11-29T12:00:00Z"})
			})
			published, err := newProviderForTest(t, fake).HasPublishedReview(t.Context(), feedbackRef(), "6102896316")
			if err != nil || published != (state != "PENDING") {
				t.Fatalf("publication = %v, err=%v", published, err)
			}
		})
	}
}

func TestGraphQLSummaryMatchesNativeRESTReview(t *testing.T) {
	summary := scmReviewSummaryFromGraphQL(map[string]any{"id": "PRR_kwDOV2jm3c8AAAABa8MvnA", "url": "https://github.com/o/r/pull/76#pullrequestreview-6102896316"})
	if !domain.ReviewMatchesPublishedID("6102896316", summary.ID, summary.URL) {
		t.Fatal("GraphQL summary did not match native REST review")
	}
}

func TestPublishedReviewRequiresRequestedHead(t *testing.T) {
	fake := newFakeGH(t)
	fake.on(http.MethodGet, "/repos/o/r/pulls/76/reviews/42", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 42, "state": "COMMENTED", "submitted_at": "2026-12-07T00:00:00Z", "commit_id": "old-head"})
	})
	for _, head := range []string{"old-head", "new-head"} {
		ref := feedbackRef()
		ref.ReviewTargetSHA = head
		ok, err := newProviderForTest(t, fake).HasPublishedReview(t.Context(), ref, "42")
		if err != nil || ok != (head == "old-head") {
			t.Fatalf("head %s: %v %v", head, ok, err)
		}
	}
}
