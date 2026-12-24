package workflow

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

func inspectStable(h *harness) Inspection {
	h.Helper()
	before := h.view()
	a, err := h.InspectRun(h.ctx, h.id.Root, nil)
	must(h.T, err)
	b, err := h.InspectRun(h.ctx, h.id.Root, nil)
	must(h.T, err)
	require.Equal(h.T, a, b)
	require.Equal(h.T, before, h.view())
	require.Equal(h.T, before.Version.Revision, a.Revision)
	require.Equal(h.T, before.State.Sequence, a.Sequence)
	require.NotEmpty(h.T, a.Events)
	return a
}

func TestRunEvidenceRetry(t *testing.T) {
	count := 0
	testReaders(t, func(string, assignment) string {
		count++
		if count == 1 {
			return "{}"
		}
		return `{"content":"candidate"}`
	})
	h := fixture(t, implementation, false)
	host := livePlanning(h, "team.specification@1")
	for range 3 {
		advanceLive(h, host)
	}
	v := inspectStable(h)
	require.Len(t, v.Steps, 3)
	failed, retry, gate := v.Steps[0], v.Steps[1], v.Steps[2]
	require.True(t, failed.Failed)
	require.False(t, failed.Received)
	require.True(t, retry.Received)
	require.Equal(t, 2, retry.Attempt)
	require.Equal(t, failed.Location, retry.Location)
	require.Equal(t, []int{1}, retry.Location.Iterations)
	require.NotEqual(t, failed.AgentTurn, retry.AgentTurn)
	require.Equal(t, "decide", gate.Control)
	require.Equal(t, "candidate", gate.Candidate.Content)
	h.observe(Observation{Source: "hold", Hold: "on_hold"})
	held := inspectStable(h)
	require.Equal(t, "on_hold", held.Hold)
	require.Empty(t, held.Steps[2].Control)
	require.Equal(t, "hold", held.WaitDetails[0].State)
	h.observe(Observation{Source: "stop", Stop: "cancelled"})
	stopped := inspectStable(h)
	require.False(t, stopped.Active)
	require.Equal(t, "stopped", stopped.Outcome)
	require.Empty(t, stopped.Steps[2].Control)
}

func TestRunEvidenceParallelPRs(t *testing.T) {
	h, s := previewRoot(t, false)
	host := liveHost(h, s, &reactionSink{}, &nativeLauncher{})
	advanceLive(h, host)
	o := Observation{Source: "two targets"}
	for i, prURL := range []string{"https://github.com/org/r/pull/2", "https://github.com/org/r/pull/1"} {
		pr := domain.PullRequest{Number: 2 - i, SessionID: h.id.Root, URL: prURL, HeadSHA: "same", BaseSHA: "base", UpdatedAt: h.now}
		checks := []domain.PullRequestCheck{
			{Name: "unit", CommitHash: pr.HeadSHA, Status: domain.PRCheckFailed, URL: pr.URL + "/checks", LogTail: "private log", CreatedAt: h.now},
			{Name: "stale", CommitHash: "old", Status: domain.PRCheckPassed, CreatedAt: h.now},
		}
		must(t, h.Store.WriteSCMObservation(h.ctx, pr, checks, nil, nil, nil, ports.ReviewWritePreserve))
		o.add(flow.Evidence("ao.ciFailure", flow.Check{State: flow.Ready, PRURL: prURL, HeadSHA: "same", Evidence: "check-" + prURL}, "build", flow.HeadSubject(nil, prURL, "same")))
	}
	h.observe(o)
	v := inspectStable(h)
	require.Len(t, v.PullRequests, 2)
	require.Len(t, v.PullRequests[0].Checks, 1)
	require.Equal(t, v.PullRequests[0].URL+"/checks", v.PullRequests[0].Checks[0].URL)
	require.Equal(t, string(domain.PRCheckFailed), v.PullRequests[0].Checks[0].Status)
	raw, err := json.Marshal(v)
	must(t, err)
	require.NotContains(t, string(raw), "private log")
	require.Len(t, v.Events[len(v.Events)-1].Observations, 2)
	require.Len(t, v.Steps, 1)
	require.Equal(t, "ao.ciFailure", v.Steps[0].Location.Event)
	require.Equal(t, v.Steps[0].Occurrence, v.Steps[0].Location.Occurrence)
	require.Equal(t, v.PullRequests[0].URL, v.Steps[0].Subjects[0].PR)
	first := h.claim("ao.sendCI")
	must(t, h.finish(h.ctx, first, Result{Value: ref("Receipt", "accepted")}))
	v = inspectStable(h)
	require.Len(t, v.Steps, 2)
	require.NotEqual(t, v.Steps[0].Occurrence, v.Steps[1].Occurrence)
	require.Equal(t, v.Steps[0].Location.Node, v.Steps[1].Location.Node)
	require.Equal(t, v.PullRequests[1].URL, v.Steps[1].Subjects[0].PR)
	require.Equal(t, h.now.UnixMilli(), v.Steps[0].ReceivedAt)
	require.Equal(t, h.now.UnixMilli(), v.Events[0].Recorded)
	require.Positive(t, v.Events[0].Sequence)
}

func TestRunEvidencePinnedHistory(t *testing.T) {
	h, s := previewRoot(t, true)
	host := liveHost(h, s, &reactionSink{}, &nativeLauncher{})
	host.Sessions = &leadReceiver{onInput: func() {}}
	advanceLive(h, host)
	v := inspectStable(h)
	require.True(t, v.GraphAvailable)
	require.Equal(t, implementation, v.Topology.Root)
	raw, err := json.Marshal(v.Topology)
	must(t, err)
	require.NotContains(t, string(raw), "Carry out")
	require.NotContains(t, string(raw), "pinned")
	require.NotEmpty(t, v.Steps[0].EffectKey)
	require.True(t, v.Steps[0].Received)
	_, err = h.InspectRun(caller.WithAgentScope(h.ctx, "agent", "project"), h.id.Root, nil)
	require.ErrorIs(t, err, ErrStale)
	_, err = h.InspectRun(h.ctx, "missing", nil)
	require.Error(t, err)
	publishPilotCopy(h, pilotCopy)
	h.restart()
	require.Equal(t, v, inspectStable(h))
	// Simulate loss of a historical graph only in this isolated scratch DB.
	db, err := sql.Open("sqlite", filepath.Join(h.dir, "ao.db"))
	must(t, err)
	defer db.Close()
	_, err = db.ExecContext(h.ctx, "DELETE FROM workflow_snapshots WHERE digest=?", v.Snapshot)
	must(t, err)
	missing := inspectStable(h)
	require.False(t, missing.GraphAvailable)
	require.Nil(t, missing.Topology)
	require.Equal(t, v.Steps[0].EffectKey, missing.Steps[0].EffectKey)
	require.True(t, missing.Steps[0].Received)
	require.Empty(t, missing.Steps[0].Location.Node)
	_, err = db.ExecContext(h.ctx, `INSERT INTO workflow_snapshots(digest,graph) VALUES(?, '{"Version":999}')`, v.Snapshot)
	must(t, err)
	require.Equal(t, missing, inspectStable(h))
}

func TestRunEvidenceHistoryWindow(t *testing.T) {
	h, host, pr := livePRGate(t, "opened")
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	advanceLive(h, host)
	gate := gateChoice(h, pr.URL+" A")
	// Keep one real gate outstanding across independent CI notifications.
	for i := range historyWindow + 2 {
		o := fact("ciFailure", "CIFailure", int64(i+1))
		h.observe(o)
		c := h.claim("ao.sendCI")
		must(t, h.finish(h.ctx, c, Result{Value: ref("Receipt", c.Effect.Key)}))
	}
	out := inspectStable(h)
	require.True(t, out.Truncated)
	require.Len(t, out.Events, historyWindow)
	require.LessOrEqual(t, len(out.Steps), historyWindow+2)
	require.Equal(t, gate.Key, out.Steps[0].Key)
	require.Equal(t, gate.Evidence, out.Steps[0].Evidence)
	require.Equal(t, "decide", out.Steps[0].Control)
}
