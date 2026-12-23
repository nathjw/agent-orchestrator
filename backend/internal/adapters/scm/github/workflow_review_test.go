package github

import (
	"encoding/json"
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
	f.on(http.MethodGet, "/repos/octocat/hello/pulls/42", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"state":"open","draft":false,"html_url":%q,"head":{"sha":%q},"base":{"sha":%q}}`, url, head, base)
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
	ref, sha, err := p.WorkflowTarget(t.Context(), url, head, "operator")
	if err != nil || sha != base {
		t.Fatal(sha, err)
	}
	if err = p.PostWorkflowReview(t.Context(), ref, ":robot: report", []WorkflowComment{{Path: "main.go", Line: 1, Side: "RIGHT", Body: ":robot: fix"}}); err != nil || posts.Load() != 1 {
		t.Fatal(err, posts.Load())
	}
}
