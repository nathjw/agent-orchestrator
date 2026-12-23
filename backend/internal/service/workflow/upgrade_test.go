package workflow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	reviews "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflowprofile"
	"github.com/stretchr/testify/assert"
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
	data, err := a.render(h.ctx, c.Effect, "")
	require.NoError(t, err)
	require.Equal(t, map[string]string{"original": large, ".gitattributes": "hidden export-ignore\n", "[route].go": "literal path"}, data.Source)
	require.Nil(t, data.Evidence)
	must(t, h.finish(h.ctx, c, Result{Failure: "invalid reply", NotAccepted: true}))
	must(t, os.Rename(filepath.Join(dir, ".git"), filepath.Join(dir, "offline")))
	h.restart()
	a = bindPanel(h, nil)
	again, err := a.render(h.ctx, h.claim("test-reader").Effect, "")
	require.NoError(t, err)
	require.Equal(t, data.Source, again.Source)
	next := Launch{Run: h.id, Plan: a.Plan, Epoch: 2, Context: flow.Record{"assign": false}}
	must(t, a.bindDesignSource(h.ctx, &next))
	require.Equal(t, h.launch.Context["source"], next.Context["source"])
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
}

func legacyDiffPin(h *harness, dir, base string, run domain.ReviewRun) Pin {
	diff := sourceGit(h.T, dir, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--src-prefix=a/", "--dst-prefix=b/", "--unified=3", base+"..."+run.TargetSHA, "--")
	return Pin{internal: true, Session: h.id.Root, Artifact: run.ID, Version: 1, Content: []byte(run.PRURL + "\n" + run.TargetSHA + "\n" + diff + "\n")}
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
	pin := legacyDiffPin(h, rec.Metadata.WorkspacePath, base, run)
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

func reviewCheckpoint(t *testing.T, scenario, scope string) (*harness, domain.PullRequest, *comparisonFixture) {
	h := fixture(t, implementation, false)
	h.now = h.now.Add(2 * time.Minute)
	_, err := h.Store.SetSessionAutoReview(h.ctx, h.id.Root, true, h.now)
	must(t, err)
	pr := domain.PullRequest{SessionID: h.id.Root, Number: 1, URL: "https://github.com/org/repo/pull/1", ReviewObservedAt: h.now, UpdatedAt: h.now}
	f := newComparisonFixture(h, &pr, scenario)
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	h.launch.Plan = scopedPlan(t, scope)
	spec := h.pin("specification")
	h.launch.Inputs["plan"] = spec.Ref()
	h.launch.Pins = []Pin{spec}
	a := bindPanel(h, nil)
	roster, err := a.Review.TaskReviewerSettings(h.ctx, h.id.Root)
	must(t, err)
	for _, id := range []string{"intent", "spec", "security"} {
		roster.Reviewers = append(roster.Reviewers, domain.TaskReviewer{ID: id, Harness: domain.ReviewerClaudeCode})
	}
	_, err = a.Review.SaveTaskReviewerSettings(h.ctx, h.id.Root, roster)
	must(t, err)
	return h, pr, f
}

func TestMissingReviewSourceBlocksOccurrence(t *testing.T) {
	testReviewBlocker(t, "missing source", "  review: {required: [needed]}", "needed")
}

func TestReviewSourceBaseRetarget(t *testing.T) {
	testReviewBlocker(t, "stacked", "", "more than 64")
}

func testReviewBlocker(t *testing.T, scenario, scope, reason string) {
	h, pr, f := reviewCheckpoint(t, scenario, scope)
	if scenario == "missing source" {
		rec, _, err := h.Store.GetSession(h.ctx, h.id.Root)
		must(t, err)
		dir := rec.Metadata.WorkspacePath
		must(t, os.WriteFile(filepath.Join(dir, "needed"), []byte("now available"), 0600))
		sourceGit(t, dir, "add", "needed")
		sourceGit(t, dir, "commit", "-qm", "supply required file")
		f.nextHead = sourceGit(t, dir, "rev-parse", "HEAD")
	}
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
	var err error
	panel.Roster, err = a.Review.TaskReviewerSettings(h.ctx, h.id.Root)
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
	require.Contains(t, fmt.Sprint(h.view().State.Failures), reason)
	if scenario == "stacked" {
		pr.BaseSHA = f.parentBase
		f.changed.Store(true)
	} else {
		pr.HeadSHA = f.nextHead
		f.advanced.Store(true)
	}
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	scan("new comparison")
	require.Empty(t, h.view().State.Failures)
	require.Equal(t, 3, calls)
	require.Len(t, h.view().Commands, 4)
}

func TestLegacyPendingReviewReader(t *testing.T) {
	h, pr, f := reviewCheckpoint(t, "legacy readers", "")
	var calls atomic.Int32
	testReaders(t, func(prompt string, data assignment) string {
		calls.Add(1)
		role, _, _ := strings.Cut(prompt, "\n")
		assert.Nil(t, data.Evidence)
		if role == "security-reviewer" {
			assert.Equal(t, map[string]string{"file": "head\n2\n3\n4\n5\n6\n7\n8\n", "policy": "unchanged"}, data.Source)
		} else {
			assert.Nil(t, data.Source)
		}
		return `{"approved":true,"summary":"checked","requiredChanges":[],"suggestions":[]}`
	})
	t.Setenv("AO_WORKFLOW_CLAUDE_CODE_NATIVE", "")
	t.Setenv("AO_WORKFLOW_CLAUDE_CODE_PORT", os.Getenv("AO_WORKFLOW_DEEPSEEK_HARNESS_PORT"))
	t.Setenv("AO_WORKFLOW_GITHUB_PRIMARY", "owner")
	p, err := workflowprofile.Bind(h.ctx, h.launch.Plan)
	must(t, err)
	h.launch.Plan = p
	bind := func() *Implementation {
		a := bindPanel(h, nil)
		reviews.WithPublicationVerifier(func(_ context.Context, run domain.ReviewRun, id string) error {
			if run.TargetSHA != pr.HeadSHA || id != "42" {
				return ErrStale
			}
			return nil
		})(a.Review)
		must(t, (&Host{GitHub: f.provider, Review: a.Review}).bindReview(h.ctx, a))
		return a
	}
	a := bind()
	snap, err := a.Auto.Collect(h.ctx, h.id.Root)
	must(t, err)
	facts := snap.ReviewEvidence(nil, true)
	require.Len(t, facts, 1)
	h.launch.Baseline = Observation{Subjects: facts[0].Subjects, Facts: facts}
	h.start()
	// Save the pre-selection reservation and settle three siblings before upgrading.
	reserve := h.claim("ao.reserveReview")
	res := a.Execute(h.ctx, reserve)
	require.Empty(t, res.Failure)
	pass := res.Value.(flow.Ref)
	rec, _, err := h.Store.GetSession(h.ctx, h.id.Root)
	must(t, err)
	dir := rec.Metadata.WorkspacePath
	run := domain.ReviewRun{ID: pass.ID, PRURL: pr.URL, TargetSHA: pr.HeadSHA}
	_, base, err := f.provider.WorkflowTarget(h.ctx, run.PRURL, run.TargetSHA, "owner")
	must(t, err)
	diff := legacyDiffPin(h, dir, base, run)
	pass.Fields["diff"] = diff.Ref()
	pass.Fields["source"] = ref("Snapshot", pr.HeadSHA)
	must(t, h.finish(h.ctx, reserve, Result{Value: pass, Pins: []Pin{diff}}))
	for _, role := range []string{"general-reviewer", "context-reviewer", "spec-reviewer"} {
		c := h.claim(role)
		out := a.read(h.ctx, c, pass.ID)
		require.Empty(t, out.Failure)
		must(t, h.finish(h.ctx, c, out))
	}
	must(t, os.WriteFile(filepath.Join(dir, "file"), []byte("local replacement"), 0600))
	sourceGit(t, dir, "commit", "-qam", "move HEAD")
	h.restart()
	a = bind()
	pending := h.view().State.Pending
	require.Len(t, pending, 1)
	for _, e := range pending {
		require.Equal(t, "security-reviewer", e.Name)
		f.changed.Store(true)
		require.ErrorContains(t, a.Panel.checkReader(h.ctx, run, e), "cannot verify")
		f.changed.Store(false)
		e.Inputs["source"] = ref("Snapshot", base)
		require.ErrorIs(t, a.Panel.checkReader(h.ctx, run, e), ErrStale)
	}
	h.dispatch(a)
	h.dispatch(a)
	require.Equal(t, int32(4), calls.Load())
	f.assertApproval(h, pr.HeadSHA, 1)
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
}
