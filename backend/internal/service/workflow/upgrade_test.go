package workflow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

func TestLegacyDesignCheckpoint(t *testing.T) {
	h := fixture(t, design, false)
	dir := t.TempDir()
	must(t, h.Store.UpsertProject(h.ctx, domain.ProjectRecord{ID: "project", Path: dir, RegisteredAt: h.now}))
	_, err := h.Store.MutateSessionRecord(h.ctx, h.id.Root, func(r *domain.SessionRecord) (bool, error) { r.Metadata.WorkspacePath = dir; return true, nil })
	must(t, err)
	git := func(args ...string) string { return sourceGit(t, dir, args...) }
	git("init", "-q")
	write := func(name, text string) { must(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0600)) }
	large := strings.Repeat("x", maxSourceFile+1)
	write("original", large)
	write("binary", "x\x00y")
	write("[route].go", "literal path")
	write(".gitattributes", "hidden export-ignore\n")
	write("hidden", "excluded")
	git("add", ".")
	git("commit", "-qm", "original")
	sha := git("rev-parse", "HEAD")
	h.launch.Context["source"] = ref("Snapshot", sha)
	h.launch.Checkout = dir
	h.start()
	h.write(h.claim("impact-reader"), "earlier analysis")
	write("original", "moved")
	git("commit", "-qam", "move HEAD")
	h.restart()
	a := bindPanel(h, nil)
	c := h.claim("test-reader")
	_, err = a.legacyDesignFiles(h.ctx, git("rev-parse", "HEAD"))
	require.ErrorIs(t, err, ErrStale)
	data, err := a.render(h.ctx, c.Effect)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"original": large, ".gitattributes": "hidden export-ignore\n", "[route].go": "literal path"}, data.Source)
	require.Nil(t, data.Evidence)
	must(t, h.finish(h.ctx, c, Result{Failure: "invalid reply", NotAccepted: true}))
	must(t, os.Rename(filepath.Join(dir, ".git"), filepath.Join(dir, "offline")))
	h.restart()
	a = bindPanel(h, nil)
	again, err := a.render(h.ctx, h.claim("test-reader").Effect)
	require.NoError(t, err)
	require.Equal(t, data.Source, again.Source)
	next := Launch{Run: h.id, Plan: a.Plan, Epoch: 2, Context: flow.Record{"assign": false}}
	must(t, a.bindDesignSource(h.ctx, &next))
	require.Equal(t, h.launch.Context["source"], next.Context["source"])
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
}

func TestLegacyPublishedReviewLookup(t *testing.T) {
	h := fixture(t, implementation, false)
	pr := domain.PullRequest{SessionID: h.id.Root, URL: "https://github.com/org/repo/pull/1"}
	f := newComparisonFixture(h, &pr, "lost response")
	run := domain.ReviewRun{ID: "old-pass", SessionID: h.id.Root, PRURL: pr.URL, TargetSHA: pr.HeadSHA, Status: domain.ReviewRunRunning}
	ref, base, err := f.provider.WorkflowTarget(h.ctx, run.PRURL, run.TargetSHA, "owner")
	must(t, err)
	rec, _, err := h.Store.GetSession(h.ctx, h.id.Root)
	must(t, err)
	diff := sourceGit(t, rec.Metadata.WorkspacePath, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--src-prefix=a/", "--dst-prefix=b/", "--unified=3", base+"..."+run.TargetSHA, "--")
	pin := Pin{internal: true, Session: h.id.Root, Artifact: run.ID, Version: 1, Content: []byte(pr.URL + "\n" + run.TargetSHA + "\n" + diff + "\n")}
	h.launch.Pins = []Pin{pin}
	h.start()
	s := PanelSubmission{DiffID: pin.Ref().ID}
	s.RunID, s.Body, s.Verdict = run.ID, "accepted before upgrade", domain.VerdictApproved
	err = f.provider.PostWorkflowReview(h.ctx, ref, reviewBody(run, s), nil)
	require.Error(t, err)
	h.restart()
	pub := publicationTarget{f.provider, "owner", bindPanel(h, nil)}
	receipt, err := pub.Lookup(h.ctx, run, s)
	require.NoError(t, err)
	require.Equal(t, "42", receipt.ID)
	require.Equal(t, int32(1), f.posts.Load())
	require.Equal(t, int32(1), f.queries.Load())
	f.changed.Store(true)
	_, err = pub.Lookup(h.ctx, run, s)
	require.Error(t, err)
	require.NotErrorIs(t, err, errComparisonChanged)
	require.Equal(t, int32(1), f.posts.Load())
}

func TestMissingReviewSourceBlocksOccurrence(t *testing.T) {
	h := fixture(t, implementation, false)
	h.now = h.now.Add(2 * time.Minute)
	_, err := h.Store.SetSessionAutoReview(h.ctx, h.id.Root, true, h.now)
	must(t, err)
	pr := domain.PullRequest{SessionID: h.id.Root, Number: 1, URL: "https://github.com/org/repo/pull/1", ReviewObservedAt: h.now, UpdatedAt: h.now}
	f := newComparisonFixture(h, &pr, "missing source")
	rec, _, err := h.Store.GetSession(h.ctx, h.id.Root)
	must(t, err)
	dir := rec.Metadata.WorkspacePath
	must(t, os.WriteFile(filepath.Join(dir, "needed"), []byte("now available"), 0600))
	sourceGit(t, dir, "add", "needed")
	sourceGit(t, dir, "commit", "-qm", "supply required file")
	f.nextHead = sourceGit(t, dir, "rev-parse", "HEAD")
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	h.launch.Plan = scopedPlan(t, "  review: {required: [needed]}")
	spec := h.pin("specification")
	h.launch.Inputs["plan"] = spec.Ref()
	h.launch.Pins = []Pin{spec}
	panel := &Panel{
		Roles:        h.launch.Plan.PanelRoles(),
		Read:         func(context.Context, string, Claim) (ReaderReceipt, error) { panic("unexpected reader") },
		LookupReader: func(context.Context, string, flow.Effect) (ReaderReceipt, error) { panic("unexpected lookup") },
	}
	a := bindPanel(h, panel)
	pub := publicationTarget{f.provider, "owner", a}
	calls := 0
	panel.Materials = func(ctx context.Context, key string, check flow.Check) (Materials, error) {
		calls++
		return pub.materials(ctx, key, check)
	}
	panel.Publisher = pub
	panel.Roster, err = a.Review.TaskReviewerSettings(h.ctx, h.id.Root)
	must(t, err)
	for _, id := range []string{"intent", "spec", "security"} {
		panel.Roster.Reviewers = append(panel.Roster.Reviewers, domain.TaskReviewer{ID: id, Harness: domain.ReviewerClaudeCode})
	}
	_, err = a.Review.SaveTaskReviewerSettings(h.ctx, h.id.Root, panel.Roster)
	must(t, err)
	h.start()
	scan := func(source string) {
		v := h.view()
		o, err := a.Candidates(h.ctx, v, source)
		must(t, err)
		if changed(v, o) {
			h.observe(o)
		}
		_, err = h.DispatchOne(h.ctx, h.id, a)
		must(t, err)
	}
	// A temporarily unavailable base object can recover on the same head.
	f.missing.Store(true)
	scan("object unavailable")
	require.Empty(t, h.view().State.Failures)
	require.Equal(t, 1, calls)
	f.missing.Store(false)
	scan("object restored")
	blocked := h.view().Revision
	for i := range 3 {
		scan(fmt.Sprint("scan", i))
	}
	require.Equal(t, blocked, h.view().Revision)
	require.Equal(t, 2, calls)
	require.Contains(t, fmt.Sprint(h.view().State.Failures), "needed")
	pr.HeadSHA = f.nextHead
	f.advanced.Store(true)
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	o, err := a.Candidates(h.ctx, h.view(), "new head")
	must(t, err)
	h.observe(o)
	h.dispatch(a)
	require.Equal(t, 3, calls)
	require.Len(t, h.view().Commands, 4)
}
