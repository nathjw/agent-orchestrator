package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/scm/scmtoken"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

var operator = domain.WorkflowPublisher{ID: 1, Login: "operator"}

func TestWorkflowReviewRequiresCurrentIdentityAndHead(t *testing.T) {
	f := newFakeGH(t)
	url := "https://github.com/octocat/hello/pull/42"
	head := strings.Repeat("a", 40)
	base := strings.Repeat("b", 40)
	f.on(http.MethodGet, "/user", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"id":1,"login":"operator"}`) })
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
	if _, _, err := p.WorkflowTarget(t.Context(), url, head, domain.WorkflowPublisher{ID: 2, Login: "other"}); err == nil {
		t.Fatal("wrong principal accepted")
	}
	if _, _, err := p.WorkflowTarget(t.Context(), url, base, operator); err == nil {
		t.Fatal("stale head accepted")
	}
	mismatch.Store(true)
	if _, _, err := p.WorkflowTarget(t.Context(), url, head, operator); err == nil {
		t.Fatal("accepted different base repository")
	}
	mismatch.Store(false)
	target, sha, err := p.WorkflowTarget(t.Context(), url, head, operator)
	if err != nil || sha != base {
		t.Fatal(sha, err)
	}
	if err = p.PostWorkflowReview(t.Context(), target.Ref(), operator, ":robot: report", []WorkflowComment{{Path: "main.go", Line: 1, Side: "RIGHT", Body: ":robot: fix"}}, func() error { return nil }); err != nil || posts.Load() != 1 {
		t.Fatal(err, posts.Load())
	}
}

func TestWorkflowReviewRedactsProviderErrors(t *testing.T) {
	f := newFakeGH(t)
	denied := func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "private provider details", http.StatusUnauthorized)
	}
	f.on(http.MethodGet, "/user", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"id":1,"login":"operator"}`) })
	f.on(http.MethodGet, "/repos/octocat/hello/pulls/42", denied)
	f.on(http.MethodPost, "/graphql", denied)
	p := newProviderForTest(t, f)
	_, _, target := p.WorkflowTarget(t.Context(), "https://github.com/octocat/hello/pull/42", strings.Repeat("a", 40), operator)
	reader, err := p.WorkflowReceiptTarget(t.Context(), "https://github.com/octocat/hello/pull/42", strings.Repeat("a", 40), operator)
	if err != nil {
		t.Fatal(err)
	}
	_, receipt := reader.FetchWorkflowReview(t.Context(), "review")
	for _, err := range []error{target, receipt} {
		if err != domain.ErrPublisherUnavailable {
			t.Fatalf("unexpected provider diagnostic %v", err)
		}
	}
}

func TestWorkflowReviewAmbiguousPost(t *testing.T) {
	for _, status := range []int{http.StatusCreated, http.StatusRequestTimeout, http.StatusBadGateway} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			f := newFakeGH(t)
			f.on(http.MethodGet, "/user", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"id":1,"login":"operator"}`) })
			ref := validMergeRequest().PR
			path := fmt.Sprintf("/repos/%s/%s/pulls/%d/reviews", ref.Repo.Owner, ref.Repo.Name, ref.Number)
			f.on(http.MethodPost, path, func(w http.ResponseWriter, r *http.Request) {
				if status == http.StatusCreated {
					w.Header().Set("Content-Length", "100")
				}
				w.WriteHeader(status)
				fmt.Fprint(w, `{"id":`)
			})
			err := newProviderForTest(t, f).PostWorkflowReview(t.Context(), ref, operator, "review", nil, func() error { return nil })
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
	f.on(http.MethodGet, "/user", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"id":1,"login":"operator"}`) })
	reader, err := newProviderForTest(t, f).WorkflowReceiptTarget(t.Context(), "https://github.com/octocat/hello/pull/42", strings.Repeat("a", 40), operator)
	if err != nil {
		t.Fatal(err)
	}
	_, err = reader.FetchWorkflowReview(t.Context(), "review")
	if err == nil || f.callsTo(http.MethodPost, "/graphql") != 2 {
		t.Fatalf("expected incomplete review pagination, got %v", err)
	}
}

func TestWorkflowPublisherReadCredential(t *testing.T) {
	f := newFakeGH(t)
	var token atomic.Value
	token.Store("first")
	source := &scmtoken.EnvCLI{Run: func(context.Context) (string, error) { return token.Load().(string), nil }}
	p, err := NewProvider(ProviderOptions{Token: source, RESTBase: f.server.URL, GraphQLURL: f.server.URL + "/graphql"})
	if err != nil {
		t.Fatal(err)
	}
	f.on(http.MethodGet, "/user", func(w http.ResponseWriter, r *http.Request) {
		// A concurrent preview refreshes the shared source before /user returns.
		token.Store("second")
		source.InvalidateToken()
		if _, err := source.Token(r.Context()); err != nil {
			t.Error(err)
		}
		fmt.Fprint(w, `{"id":1,"login":"operator"}`)
	})
	check := func(r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer first" {
			t.Errorf("unchecked credential used for %s", r.URL.Path)
		}
	}
	url := "https://github.com/octocat/hello/pull/42"
	sha := strings.Repeat("a", 40)
	f.on(http.MethodGet, "/repos/octocat/hello/pulls/42", func(w http.ResponseWriter, r *http.Request) {
		check(r)
		fmt.Fprintf(w, `{"state":"open","html_url":%q,"head":{"sha":%q},"base":{"sha":%q,"repo":{"full_name":"octocat/hello"}}}`, url, sha, strings.Repeat("b", 40))
	})
	f.on(http.MethodPost, "/graphql", func(w http.ResponseWriter, r *http.Request) {
		check(r)
		first := f.callsTo(http.MethodPost, "/graphql") == 1
		fmt.Fprintf(w, `{"data":{"repo":{"pullRequest":{"reviewSummaries":{"pageInfo":{"hasPreviousPage":false},"nodes":[]},"reviewThreads":{"pageInfo":{"hasPreviousPage":%t,"startCursor":"next"},"nodes":[]}}}}}`, first)
	})
	f.on(http.MethodGet, "/repos/octocat/hello", func(w http.ResponseWriter, r *http.Request) {
		check(r)
		fmt.Fprint(w, `{"id":101,"full_name":"octocat/hello"}`)
	})
	f.on(http.MethodGet, "/repos/octocat/hello/pulls/42/reviews/7", func(w http.ResponseWriter, r *http.Request) {
		check(r)
		fmt.Fprintf(w, `{"id":7,"state":"COMMENTED","submitted_at":"now","commit_id":%q}`, sha)
	})
	target, _, err := p.WorkflowTarget(t.Context(), url, sha, operator)
	if err != nil {
		t.Fatal(err)
	}
	if repo, err := target.Repositories().ResolveGitHubRepository(t.Context(), "octocat", "hello"); err != nil || repo.ID != 101 {
		t.Fatal("repository confirmation", err)
	}
	if _, err := target.FetchWorkflowReview(t.Context(), "review"); err != nil || f.callsTo(http.MethodPost, "/graphql") != 2 {
		t.Fatal("receipt pagination", err)
	}
	if ok, err := target.HasPublishedReview(t.Context(), target.Ref(), "7"); !ok || err != nil {
		t.Fatal("final REST verification", err)
	}
	other := target.Ref()
	other.ReviewTargetSHA = strings.Repeat("b", 40)
	if ok, err := target.HasPublishedReview(t.Context(), other, "7"); ok || err == nil {
		t.Fatal("accepted a different pass target")
	}
}

func TestWorkflowPublisherFreshCredentialAtWrite(t *testing.T) {
	f := newFakeGH(t)
	var credential atomic.Value
	credential.Store("first")
	source := &scmtoken.EnvCLI{Run: func(context.Context) (string, error) {
		value := credential.Load().(string)
		if value == "" {
			return "", errors.New("private authentication details")
		}
		return value, nil
	}}
	p, err := NewProvider(ProviderOptions{Token: source, RESTBase: f.server.URL})
	if err != nil {
		t.Fatal(err)
	}
	f.on(http.MethodGet, "/user", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") != "" {
			t.Error("cached identity check")
		}
		w.Header().Set("ETag", "cached")
		if r.Header.Get("Authorization") == "Bearer first" {
			fmt.Fprint(w, `{"id":1,"login":"operator","type":"User"}`)
		} else {
			fmt.Fprint(w, `{"id":2,"login":"operator","type":"User"}`)
		}
	})
	ctx := t.Context()
	if cached, err := p.AuthenticatedIdentity(ctx); err != nil || cached.Login != operator.Login {
		t.Fatal(cached, err)
	}
	approved, err := p.WorkflowPublisher(ctx)
	if err != nil || approved != operator {
		t.Fatal(approved, err)
	}
	ref := validMergeRequest().PR
	path := fmt.Sprintf("/repos/%s/%s/pulls/%d/reviews", ref.Repo.Owner, ref.Repo.Name, ref.Number)
	f.on(http.MethodPost, path, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer first" {
			t.Error("posted with an unchecked credential")
		}
		fmt.Fprint(w, `{"id":42}`)
	})
	revoked := errors.New("consent withdrawn during account check")
	if err = p.PostWorkflowReview(ctx, ref, approved, "review", nil, func() error { return revoked }); err != revoked {
		t.Fatal("ignored final guard", err)
	}
	for _, test := range []struct {
		credential string
		want       error
	}{{"second", domain.ErrPublisherChanged}, {"", domain.ErrPublisherUnavailable}, {"first", nil}} {
		credential.Store(test.credential)
		err = p.PostWorkflowReview(ctx, ref, approved, "review", nil, func() error { credential.Store("second"); return nil })
		if err != test.want {
			t.Fatalf("unexpected publisher error %v", err)
		}
	}
	if n := f.callsTo(http.MethodPost, path); n != 1 {
		t.Fatal(n)
	}
}
