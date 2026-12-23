package workflow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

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
