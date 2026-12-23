package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestWorkflowReviewRequiresCurrentIdentityAndHead(t *testing.T) {
	f := newFakeGH(t)
	url := "https://github.com/octocat/hello/pull/42"
	head := strings.Repeat("a", 40)
	base := strings.Repeat("b", 40)
	f.on(http.MethodGet, "/user", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"login":"operator"}`) })
	var mismatch atomic.Bool
	f.on(http.MethodGet, "/repos/octocat/hello/pulls/42", func(w http.ResponseWriter, r *http.Request) {
		repo := "octocat/hello"
		if mismatch.Load() {
			repo = "octocat/other"
		}
		fmt.Fprintf(w, `{"state":"open","draft":false,"html_url":%q,"head":{"sha":%q},"base":{"sha":%q,"repo":{"full_name":%q}}}`, url, head, base, repo)
	})
	var posts atomic.Int32
	f.on(http.MethodPost, "/repos/octocat/hello/pulls/42/reviews", func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		var body struct {
			Event, Body string
			Commit      string `json:"commit_id"`
			Comments    []WorkflowComment
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Event != "COMMENT" || body.Commit != head || body.Body != ":robot: report" || len(body.Comments) != 1 || body.Comments[0].Path != "main.go" {
			t.Errorf("unexpected review %+v", body)
		}
		fmt.Fprint(w, `{"id":42}`)
	})
	p := newProviderForTest(t, f)
	if _, _, err := p.WorkflowTarget(t.Context(), url, head, "other"); err == nil {
		t.Fatal("wrong principal accepted")
	}
	if _, _, err := p.WorkflowTarget(t.Context(), url, base, "operator"); err == nil {
		t.Fatal("stale head accepted")
	}
	mismatch.Store(true)
	if _, _, err := p.WorkflowTarget(t.Context(), url, head, "operator"); err == nil {
		t.Fatal("accepted different base repository")
	}
	mismatch.Store(false)
	ref, sha, err := p.WorkflowTarget(t.Context(), url, head, "operator")
	if err != nil || sha != base {
		t.Fatal(sha, err)
	}
	if err = p.PostWorkflowReview(t.Context(), ref, ":robot: report", []WorkflowComment{{Path: "main.go", Line: 1, Side: "RIGHT", Body: ":robot: fix"}}); err != nil || posts.Load() != 1 {
		t.Fatal(err, posts.Load())
	}
}

func TestWorkflowReviewAmbiguousPost(t *testing.T) {
	for _, status := range []int{http.StatusCreated, http.StatusRequestTimeout, http.StatusBadGateway} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			f := newFakeGH(t)
			ref := validMergeRequest().PR
			path := fmt.Sprintf("/repos/%s/%s/pulls/%d/reviews", ref.Repo.Owner, ref.Repo.Name, ref.Number)
			f.on(http.MethodPost, path, func(w http.ResponseWriter, r *http.Request) {
				if status == http.StatusCreated {
					w.Header().Set("Content-Length", "100")
				}
				w.WriteHeader(status)
				fmt.Fprint(w, `{"id":`)
			})
			err := newProviderForTest(t, f).PostWorkflowReview(t.Context(), ref, "review", nil)
			if err == nil || errors.Is(err, ErrWorkflowReviewRefused) || f.callsTo(http.MethodPost, path) != 1 {
				t.Fatalf("expected one ambiguous write, got %v", err)
			}
		})
	}
}

func TestWorkflowReviewRejectsRepeatingSummaryCursor(t *testing.T) {
	f := newFakeGH(t)
	f.on(http.MethodPost, "/graphql", func(w http.ResponseWriter, r *http.Request) {
		var request struct{ Query string }
		if json.NewDecoder(r.Body).Decode(&request) != nil || f.callsTo(http.MethodPost, "/graphql") > 2 {
			t.Error("unexpected review page request")
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		summaries, _, _ := strings.Cut(request.Query, "reviewThreads(")
		if !strings.Contains(summaries, "pageInfo{ hasPreviousPage startCursor }") {
			t.Error("missing summary pagination", request.Query)
		}
		fmt.Fprint(w, `{"data":{"repo":{"pullRequest":{"reviewSummaries":{"pageInfo":{"hasPreviousPage":true,"startCursor":"same"},"nodes":[]},"reviewThreads":{"pageInfo":{"hasPreviousPage":false},"nodes":[]}}}}}`)
	})
	_, err := newProviderForTest(t, f).FetchWorkflowReview(t.Context(), validMergeRequest().PR, "owner", "review")
	if err == nil || f.callsTo(http.MethodPost, "/graphql") != 2 {
		t.Fatalf("expected incomplete review pagination, got %v", err)
	}
}
