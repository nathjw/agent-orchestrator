package workflow

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/scm/github"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type comparisonFixture struct {
	provider *github.Provider
	changed  atomic.Bool
	posts    atomic.Int32
}

func newComparisonFixture(h *harness, pr *domain.PullRequest, scenario string) *comparisonFixture {
	t := h.T
	dir := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.Output()
		must(t, err)
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	commitFile := func(text string) string {
		must(t, os.WriteFile(filepath.Join(dir, "file"), []byte(text), 0600))
		git("add", "file")
		git("-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "-qm", text)
		return git("rev-parse", "HEAD")
	}
	original, other := commitFile("original"), commitFile("other")
	pr.HeadSHA = commitFile("head")
	_, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(rec *domain.SessionRecord) (bool, error) {
		rec.Metadata.WorkspacePath = dir
		return true, nil
	})
	must(t, err)
	f := &comparisonFixture{}
	var report atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user":
			fmt.Fprint(w, `{"login":"owner"}`)
		case "/repos/org/repo/pulls/1":
			base := original
			if f.changed.Load() {
				base = other
			}
			fmt.Fprintf(w, `{"state":"open","html_url":%q,"head":{"sha":%q},"base":{"sha":%q}}`, pr.URL, pr.HeadSHA, base)
		case "/repos/org/repo/pulls/1/reviews":
			f.posts.Add(1)
			var posted struct{ Body string }
			if err := json.NewDecoder(r.Body).Decode(&posted); err != nil {
				t.Error(err)
			}
			report.Store(posted.Body)
			if scenario == "retarget during recovery" {
				http.Error(w, "lost acknowledgement", http.StatusBadGateway)
				return
			}
			if scenario == "retarget during post" {
				f.changed.Store(true)
			}
			fmt.Fprint(w, `{"id":42}`)
		case "/graphql":
			fmt.Fprintf(w, `{"data":{"repo":{"pullRequest":{"reviewSummaries":{"nodes":[{"id":"PRR_node","state":"COMMENTED","url":"%s#pullrequestreview-42","body":%q,"author":{"login":"owner"},"commit":{"oid":%q}}]},"reviewThreads":{"pageInfo":{"hasPreviousPage":false},"nodes":[]}}}}}`, pr.URL, report.Load(), pr.HeadSHA)
		default:
			t.Error(r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)
	f.provider, err = github.NewProvider(github.ProviderOptions{RESTBase: srv.URL, GraphQLURL: srv.URL + "/graphql"})
	must(t, err)
	return f
}
