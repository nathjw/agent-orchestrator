package workflow

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

// The controlled journeys script gives both test processes the same empty
// scratch directory. Marshal the operator response without rebuilding any
// events, identities, or statuses in the renderer fixture.
func recordInspection(t *testing.T, name string, view any) {
	t.Helper()
	if dir := os.Getenv("AO_WORKFLOW_TEST_INSPECTIONS"); dir != "" {
		data, err := json.Marshal(view)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, name+".json"), data, 0600))
	}
}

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

func TestRunEvidenceNativeRoster(t *testing.T) {
	h := fixture(t, implementation, false)
	var out Inspection
	for _, head := range []string{"A", "B"} {
		main := domain.ReviewRun{ID: "main-" + head, BatchID: head, ReviewID: "primary", SessionID: h.id.Root,
			Harness: domain.ReviewerCodex, PRURL: "https://github.com/org/r/pull/1", TargetSHA: head,
			Status: domain.ReviewRunRunning, CreatedAt: h.now}
		settings := map[string]string{"primary": "general", "launch-" + head: "security"}
		snapshot, err := json.Marshal(map[string]any{"MemberSettings": settings, "Main": "private settings"})
		must(t, err)
		main.PanelSnapshot = string(snapshot)
		if head == "A" {
			must(t, h.Store.UpsertReview(h.ctx, domain.Review{ID: main.ReviewID, SessionID: h.id.Root,
				ProjectID: "project", Harness: main.Harness, CreatedAt: h.now, UpdatedAt: h.now}))
		}
		must(t, h.Store.InsertReviewRun(h.ctx, main))
		out.Steps = append(out.Steps, StepView{ReviewBatch: head})
		for id, role := range settings {
			if id != main.ReviewID {
				must(t, h.Store.UpsertReview(h.ctx, domain.Review{ID: id, Slot: id, SessionID: h.id.Root,
					ProjectID: "project", Harness: main.Harness, CreatedAt: h.now, UpdatedAt: h.now}))
			}
			child := main
			child.ID, child.ReviewID, child.ParentRunID, child.PanelSnapshot = role+head, id, main.ID, ""
			child.BatchID = child.ID
			must(t, h.Store.InsertReviewRun(h.ctx, child))
		}
	}
	must(t, h.Store.WorkflowRead(h.ctx, func(q *gen.Queries) error {
		return out.reviewEvidence(h.ctx, q, h.id.Root, flow.RunState{}, nil)
	}))
	require.Len(t, out.Reviews, 6)
	for _, row := range out.Reviews {
		if row.Parent == "" {
			require.Empty(t, row.SettingID)
			require.EqualValues(t, 2, row.ExpectedReports)
		} else {
			require.Equal(t, strings.TrimSuffix(row.ID, row.Head), row.SettingID)
		}
	}
	raw, err := json.Marshal(out)
	must(t, err)
	require.NotContains(t, string(raw), "private settings")
}

func TestRunEvidenceRetry(t *testing.T) {
	testReaders(t, func(string, assignment) string {
		return `{"content":"candidate"}`
	})
	h := fixture(t, implementation, false)
	host := livePlanning(h, "team.specification@1")
	// Only confirmed nondelivery may retry an ordinary agent.
	schedule := host.scheduleReader
	host.scheduleReader = func(func() error) {}
	advanceLive(h, host)
	cmd := h.view().Commands[0]
	e, err := request(cmd)
	must(t, err)
	must(t, h.finish(h.ctx, Claim{Run: h.id, Version: h.view().Version, Effect: e, Generation: cmd.Generation}, Result{NotAccepted: true, Failure: "delivery refused"}))
	host.scheduleReader = schedule
	for range 3 {
		advanceLive(h, host)
	}
	v := inspectStable(h)
	require.Len(t, v.Steps, 3)
	failed, retry, gate := v.Steps[0], v.Steps[1], v.Steps[2]
	require.True(t, failed.Failed)
	require.Equal(t, "not_delivered", failed.Conversation.State)
	require.False(t, failed.Received)
	require.True(t, retry.Received)
	require.Equal(t, 2, retry.Attempt)
	require.Equal(t, failed.Location, retry.Location)
	require.Equal(t, []int{1}, retry.Location.Iterations)
	require.NotEqual(t, failed.AgentTurn, retry.AgentTurn)
	require.Equal(t, "decide", gate.Control)
	require.Equal(t, "candidate", gate.Candidate.Content)
	recordInspection(t, "retry", v)
	h.observe(Observation{Source: "hold", Hold: "on_hold"})
	held := inspectStable(h)
	require.Equal(t, "on_hold", held.Hold)
	require.Empty(t, held.Steps[2].Control)
	require.Equal(t, "hold", held.WaitDetails[0].State)
	h.observe(Observation{Source: "stop", Stop: "cancelled"})
	stopped := inspectStable(h)
	recordInspection(t, "stopped", stopped)
	require.False(t, stopped.Active)
	require.Equal(t, "stopped", stopped.Outcome)
	require.Empty(t, stopped.Steps[2].Control)
}

func TestRunEvidenceParallelPRs(t *testing.T) {
	t.Run("same wake", func(t *testing.T) { inspectParallelPRs(t, false) })
	t.Run("separate wakes", func(t *testing.T) { inspectParallelPRs(t, true) })
}

func inspectParallelPRs(t *testing.T, separate bool) {
	h, s := previewRoot(t, false)
	host := liveHost(h, s, &reactionSink{}, &nativeLauncher{})
	advanceLive(h, host)
	if separate {
		recordInspection(t, "local", inspectStable(h))
	}
	o := Observation{Source: "two targets"}
	for i, prURL := range []string{"https://github.com/org/r/pull/2", "https://github.com/org/r/pull/1"} {
		pr := domain.PullRequest{Number: 2 - i, SessionID: h.id.Root, URL: prURL, HeadSHA: "same", BaseSHA: "base", UpdatedAt: h.now}
		checks := []domain.PullRequestCheck{
			{Name: "unit", CommitHash: pr.HeadSHA, Status: domain.PRCheckFailed, URL: pr.URL + "/checks", LogTail: "private log", CreatedAt: h.now},
			{Name: "stale", CommitHash: "old", Status: domain.PRCheckPassed, CreatedAt: h.now},
		}
		must(t, h.Store.WriteSCMObservation(h.ctx, pr, checks, nil, nil, nil, ports.ReviewWritePreserve))
		o.add(flow.Evidence("ao.ciFailure", flow.Check{State: flow.Ready, PRURL: prURL, HeadSHA: "same", Evidence: "check-" + prURL}, "build", flow.HeadSubject(nil, prURL, "same")))
		if separate && i == 0 {
			h.observe(o)
			o = Observation{Source: "second wake"}
		}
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
	last := v.Events[len(v.Events)-1]
	firstPR, secondPR := v.PullRequests[0], v.PullRequests[1]
	if separate {
		recordInspection(t, "two-prs", v)
		// Separate wakes preserve arrival order even when the lead is busy.
		firstPR, secondPR = secondPR, firstPR
		require.Len(t, last.Observations, 1)
		require.Empty(t, last.Changes)
		require.True(t, slices.ContainsFunc(v.WaitDetails, func(w RunWait) bool {
			return w.Reason == "resource_busy" && w.Location.Occurrence == last.Observations[0].Key
		}))
	} else {
		require.Len(t, last.Observations, 2)
	}
	require.Len(t, v.Steps, 1)
	require.Equal(t, "ao.ciFailure", v.Steps[0].Location.Event)
	require.Equal(t, v.Steps[0].Occurrence, v.Steps[0].Location.Occurrence)
	require.Equal(t, firstPR.URL, v.Steps[0].Subjects[0].PR)
	first := h.claim("ao.sendCI")
	must(t, h.finish(h.ctx, first, Result{Value: ref("Receipt", "accepted")}))
	v = inspectStable(h)
	if separate {
		recordInspection(t, "two-dispatched", v)
	}
	require.Len(t, v.Steps, 2)
	require.False(t, v.Truncated)
	require.Contains(t, v.Events, last)
	require.True(t, slices.ContainsFunc(last.Observations, func(o RunObservation) bool {
		return o.Key == v.Steps[1].Occurrence && o.PR == secondPR.URL
	}))
	require.NotEqual(t, v.Steps[0].Occurrence, v.Steps[1].Occurrence)
	require.Equal(t, v.Steps[0].Location.Node, v.Steps[1].Location.Node)
	require.Equal(t, secondPR.URL, v.Steps[1].Subjects[0].PR)
	require.Equal(t, h.now.UnixMilli(), v.Steps[0].ReceivedAt)
	require.Equal(t, h.now.UnixMilli(), v.Events[0].Recorded)
	require.Positive(t, v.Events[0].Sequence)
}

func parallelApprovalSource() string {
	return strings.Replace(flow.Implementation, "      - {emit: opened, value: $event}", `      - id: approvals
        parallel:
          - {id: first, human: First, with: {target: $event}, choices: [approve]}
          - {id: second, human: Second, with: {target: $event}, choices: [approve]}
        join: all
      - {emit: opened, value: $event}`, 1)
}

func TestRunEvidenceRetarget(t *testing.T) {
	h, host, pr := liveGateSource(t, parallelApprovalSource())
	write := func(h *harness, host *Host, pr domain.PullRequest) {
		must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
		advanceLive(h, host)
	}
	write(h, host, pr)
	choice := gateChoice(h, pr.URL+" A")
	_, err := h.InspectRun(h.ctx, h.id.Root, &choice)
	must(t, err)
	pr.HeadSHA = "B"
	write(h, host, pr)
	gates := inspectStable(h)
	require.Len(t, gates.Groups, 1)
	require.Len(t, gates.Steps, 4)
	require.Len(t, gates.Groups[0].Outstanding, 2)
	recordInspection(t, "retarget", gates)

	h, host, pr = livePRGate(t, "wait")
	write(h, host, pr)
	gateChoice(h, pr.URL+" A")
	pr.Closed = true
	write(h, host, pr)
	wait := inspectStable(h)
	require.Contains(t, wait.Waits, "awaiting ao.prOpened")
	recordInspection(t, "reopened", wait)
}

func TestRunEvidenceClosedParallelGates(t *testing.T) {
	h, host, pr := liveGateSource(t, parallelApprovalSource())
	write := func(p domain.PullRequest) {
		must(t, h.Store.WriteSCMObservation(h.ctx, p, nil, nil, nil, nil, ports.ReviewWritePreserve))
	}
	other := pr
	other.Number, other.URL = 43, "https://github.com/org/repo/pull/43"
	write(pr)
	write(other)
	advanceLive(h, host)
	choice := gateChoice(h, pr.URL+" A")
	_, err := h.InspectRun(h.ctx, h.id.Root, &choice)
	must(t, err)
	before := inspectStable(h)
	require.Len(t, before.Groups, 2)
	i := slices.IndexFunc(before.Groups, func(g RunGroup) bool { return len(g.Completed) == 1 })
	require.NotEqual(t, -1, i)
	require.Len(t, before.Groups[i].Outstanding, 1)

	pr.Closed = true
	write(pr)
	advanceLive(h, host)
	after := inspectStable(h)
	require.True(t, after.Active)
	require.Len(t, after.Groups, 2)
	closed, open := after.Groups[i], after.Groups[1-i]
	require.Equal(t, before.Groups[i].ID, closed.ID)
	fact, ok := h.view().State.Facts[closed.Location.Occurrence]
	require.True(t, ok)
	require.False(t, fact.OpenedHeadRetired(nil))
	require.False(t, closed.Joined)
	require.True(t, closed.Superseded)
	require.Empty(t, closed.Outstanding)
	require.False(t, open.Superseded)
	require.Equal(t, []string{"first", "second"}, open.Outstanding)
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
	recordInspection(t, "missing", missing)
	require.False(t, missing.GraphAvailable)
	require.Nil(t, missing.Topology)
	require.Equal(t, v.Steps[0].EffectKey, missing.Steps[0].EffectKey)
	require.True(t, missing.Steps[0].Received)
	require.Empty(t, missing.Steps[0].Location.Node)
	_, err = db.ExecContext(h.ctx, `INSERT INTO workflow_snapshots(digest,graph) VALUES(?, '{"Version":999}')`, v.Snapshot)
	must(t, err)
	require.Equal(t, missing, inspectStable(h))
	agent := inspectAsAgent(t, h)
	require.False(t, agent.GraphAvailable)
	require.True(t, agent.Partial)
	require.Equal(t, v.Steps[0].Status, agent.Steps[0].Status)
	require.Empty(t, agent.Steps[0].Node)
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
	agent := inspectAsAgent(t, h)
	require.True(t, agent.Partial)
	require.Equal(t, "awaiting human decision", agent.Steps[0].Status)
	require.Len(t, out.Events, historyWindow)
	require.LessOrEqual(t, len(out.Steps), historyWindow+2)
	require.Equal(t, gate.Key, out.Steps[0].Key)
	require.Equal(t, gate.Evidence, out.Steps[0].Evidence)
	require.Equal(t, "decide", out.Steps[0].Control)

	before := h.view()
	cursor := out.OlderBefore
	require.Positive(t, cursor)
	var gatePage int64
	for cursor > 0 {
		page, err := h.InspectHistory(h.ctx, h.id.Root, cursor)
		must(t, err)
		require.Less(t, page.OlderBefore, cursor)
		require.NotEmpty(t, page.Events)
		require.LessOrEqual(t, len(page.Events), historyWindow)
		for _, event := range page.Events {
			require.Less(t, event.Revision, cursor)
		}
		for _, s := range page.Steps {
			require.Empty(t, s.Control)
			require.Empty(t, s.Key)
			require.Empty(t, s.Evidence)
			if s.EffectKey == gate.Key {
				gatePage = cursor
				require.Equal(t, "gate", s.Status)
			}
		}
		cursor = page.OlderBefore
	}
	require.Positive(t, gatePage)
	require.Equal(t, before, h.view())
	_, err := h.InspectHistory(caller.WithAgentScope(h.ctx, "agent", "project"), h.id.Root, 2)
	require.ErrorIs(t, err, ErrStale)

	// Settling the gate doesn't move its command to the latest window.
	gate.Notes = "Verified the recipient"
	live, err := h.InspectRun(h.ctx, h.id.Root, &gate)
	must(t, err)
	for _, step := range live.Steps {
		require.NotEqual(t, gate.Key, step.EffectKey)
	}
	require.True(t, slices.ContainsFunc(live.Events, func(event RunEvent) bool {
		return slices.ContainsFunc(event.Changes, func(change RunChange) bool {
			return change.Key == gate.Key && change.Kind == "accepted"
		})
	}))
	refreshed, err := h.InspectHistory(h.ctx, h.id.Root, gatePage)
	must(t, err)
	index := slices.IndexFunc(refreshed.Steps, func(step StepView) bool { return step.EffectKey == gate.Key })
	require.GreaterOrEqual(t, index, 0)
	step := refreshed.Steps[index]
	require.Equal(t, gate.Revision, step.Revision)
	require.Equal(t, &DecisionView{Actor: "daemon-control", Choice: gate.Choice, Notes: gate.Notes}, step.Decision)
	require.Empty(t, step.Control)
	require.Empty(t, step.Key)
	require.Empty(t, step.Evidence)
}

func inspectAsAgent(t *testing.T, h *harness) AgentRun {
	t.Helper()
	root, ok, err := h.Store.GetSession(h.ctx, h.id.Root)
	require.NoError(t, err)
	require.True(t, ok)
	id := string(root.ID)
	agent := caller.WithAgentIdentity(caller.With(h.ctx, id), id, string(root.ProjectID), root.CreatedAt.UTC().Format(time.RFC3339Nano))
	before := h.view()
	_, err = h.InspectAgentRun(caller.WithAgentIdentity(agent, id, "foreign", root.CreatedAt.UTC().Format(time.RFC3339Nano)), root.ID)
	require.Error(t, err)
	require.ErrorIs(t, h.Decide(agent, h.id, Decision{RequestID: "blocked"}), ErrStale)
	require.ErrorIs(t, h.recheck(agent, h.id, GateInput{RequestID: "blocked"}), ErrStale)
	out, err := h.InspectAgentRun(agent, root.ID)
	require.NoError(t, err)
	require.Equal(t, before, h.view())
	return out
}

func TestRunEvidenceAgentSupersededReceipt(t *testing.T) {
	h, _, _ := livePRGate(t, "opened")
	h.observe(fact("ciFailure", "CIFailure", 1))
	c := h.claim("ao.sendCI")
	must(t, h.finish(h.ctx, c, Result{Unknown: true}))
	h.now = h.now.Add(lease + time.Second)
	must(t, h.Reconcile(h.ctx, h.id, c.Effect.Key, fake{inspect: func(Claim) Result { return Result{Unknown: true} }}))
	h.observe(Observation{Source: "replacement", Subjects: fact("ciFailure", "CIFailure", 2).Subjects})
	operator := inspectStable(h)
	step := operator.Steps[0]
	require.True(t, step.Superseded)
	require.Equal(t, "inspection", step.Status)
	agent := inspectAsAgent(t, h)
	require.Equal(t, step.Status, agent.Steps[0].Status)
	require.Contains(t, agent.Blockers, "A person must inspect an uncertain receipt")
	must(t, h.recheck(h.ctx, h.id, GateInput{Key: step.Key, Revision: step.Revision, Evidence: step.Evidence, RequestID: "look-up"}))
	agent = inspectAsAgent(t, h)
	require.Equal(t, "checking", agent.Steps[0].Status)
	require.NotEmpty(t, agent.Blockers)
}

func TestRunEvidenceAgentWatchWithoutCommand(t *testing.T) {
	for _, state := range []flow.State{flow.Unknown, flow.Failed} {
		t.Run(string(state), func(t *testing.T) {
			h, _, _ := livePRGate(t, "opened")
			o := fact("mergeEligible", "MergeTarget", 1)
			o.Subjects[0].Identity = "private-subject"
			o.Facts[0].Check = flow.Check{State: state, Reason: "private-reason", Evidence: "private-evidence"}
			h.observe(o)
			require.Empty(t, h.view().Commands)
			require.Empty(t, h.view().State.Failures)
			agent := inspectAsAgent(t, h)
			require.True(t, slices.ContainsFunc(agent.Steps, func(step AgentStep) bool {
				return step.Kind == "watch" && step.Name == "ao.mergeEligible" && step.Status == string(state)
			}), "%+v", agent)
			require.Contains(t, agent.Blockers, "ao.mergeEligible check "+string(state))
			raw, err := json.Marshal(agent)
			require.NoError(t, err)
			require.NotContains(t, string(raw), "private-")
		})
	}
}

func TestRunEvidencePlanningLead(t *testing.T) {
	h := fixture(t, implementation, false)
	host := livePlanning(h, "ao.planning@1")
	lead := &designLead{Sessions: host.Sessions}
	host.Sessions = lead
	advanceLive(h, host)
	view := inspectStable(h)
	require.Len(t, lead.inputs, 1)
	require.Contains(t, view.Waits, "awaiting ao.taskCompleted")
	recordInspection(t, "planning-lead", view)
}

func TestRunEvidenceEndings(t *testing.T) {
	const path = ".ao/attachments/attachment-1.pdf"
	const document = "%PDF-1.4\nsource material"
	for _, tc := range []struct {
		name     string
		files    []domain.WorkflowInput
		commands int
	}{
		{"no-findings", []domain.WorkflowInput{{Path: path, Content: []byte(document)}}, 2},
		{"renamed-input", []domain.WorkflowInput{{Path: path, Content: []byte(document)}}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := fixture(t, implementation, false)
			must(t, h.Store.UpsertProject(h.ctx, domain.ProjectRecord{ID: "project", Kind: domain.ProjectKindScratch, Path: h.dir, RegisteredAt: h.now}))
			publishReader := func(ref string) {
				t.Helper()
				for _, template := range flow.IncludedTemplates() {
					if template.Ref == "ao.evidence-reader@1" {
						source, err := flow.DuplicateTemplate(template, ref)
						must(t, err)
						_, err = h.Store.AgentTemplates(h.ctx, "project", flow.TemplateRequest{Operation: "publish", Ref: ref, Source: source})
						must(t, err)
						return
					}
				}
				t.Fatal("missing reader")
			}
			publishReader("team.reader@1")
			for _, d := range flow.ExampleDefinitions() {
				if d.Ref == "team.research@1" {
					d.Source = strings.Replace(d.Source, "ao.evidence-reader@1", "team.reader@1", 1)
					if tc.name == "renamed-input" {
						d.Source = strings.NewReplacer("files:", "receipts:", "$in.files", "$in.receipts", "briefing:", "letter:",
							"  - if: {empty: $material.claims}", "  - {id: summary, transform: {items: $material.claims}}\n  - if: {empty: $summary.items}").Replace(d.Source)
						first, _, _ := strings.Cut(strings.Split(d.Source, "    parallel:\n")[1], "      - id: challenge")
						d.Source = strings.Replace(d.Source, "    join: all", strings.Replace(first, "id: support", "id: audit", 1)+"    join: all", 1)
					}
					d.Ref = "team.comparison@2"
					d.Source = strings.Replace(d.Source, "team.research@1", d.Ref, 1)
					d.Source = inlineAgent(t, d.Source, "critical-reader", "codex", "test", "high")
					_, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", d)
					must(t, err)
				}
			}
			var readers atomic.Int32
			h.Agents.(*controlledAgents).onAssignment = func(ctx context.Context, id domain.SessionID, request string, data assignment) {
				readers.Add(1)
				if len(data.Files) != 1 {
					t.Errorf("expected one pinned source, got %d", len(data.Files))
				}
				for ref, file := range data.Files {
					got, err := h.AgentArtifact(ctx, id, request, ref, 0)
					if err != nil || file.Name != filepath.Base(path) || string(got) != document {
						t.Errorf("reader did not receive the launch attachment: %s, %v", file.Name, err)
					}
				}
			}
			const question = "How could AO support foldable Android phones?"
			testReaders(t, func(_ string, data assignment) string { return `{"claims":[],"gaps":[]}` })
			host := provisionPlanning(h, "team.comparison@2", question, true, tc.files...)
			publishReader("team.reader@2")
			for range 4 {
				advanceLive(h, host)
			}
			view := inspectStable(h)
			recordInspection(t, tc.name, view)
			require.Equal(t, "insufficient", view.Outcome)
			require.False(t, view.Active)
			require.Len(t, view.Steps, tc.commands)
			require.Equal(t, tc.commands, int(readers.Load()))
			for _, s := range view.Steps {
				require.True(t, s.Received)
				require.NotEmpty(t, s.AgentSession)
				require.Len(t, s.InputVersions, 1)
			}
			require.NotNil(t, view.Exit)
			require.Equal(t, view.Outcome, view.Exit.Outcome)
			require.Equal(t, view.WorkflowRef, view.Exit.Workflow)
			require.NotEmpty(t, view.Exit.Guidance)
			require.Empty(t, view.DraftQuestion)
			require.True(t, view.DraftQuestionProvided)
			draft, err := h.InspectDraft(h.ctx, h.id.Root, view.Run)
			must(t, err)
			require.Equal(t, question, draft.DraftQuestion)
			_, err = h.InspectDraft(h.ctx, h.id.Root, "different")
			require.Error(t, err)
			h.restart()
			after := inspectStable(h)
			require.Equal(t, view.Exit, after.Exit)
			scoped := inspectAsAgent(t, h)
			require.Equal(t, view.Exit, scoped.Exit)
			recordInspection(t, tc.name+"-scoped", scoped)
			history, err := h.InspectHistory(h.ctx, h.id.Root, view.Revision+1)
			must(t, err)
			require.Equal(t, view.Exit, history.Exit)
			if tc.commands > 0 {
				var sources []string
				for _, step := range history.Steps {
					sources = append(sources, step.AgentSource)
					if step.AgentSource == "linked" {
						require.Equal(t, "team.reader@1", step.Template)
					}
					require.NotEmpty(t, step.AgentSettings)
					require.Empty(t, step.Control)
				}
				require.Contains(t, sources, "linked")
				require.Contains(t, sources, "independent")
				if tc.name == "no-findings" {
					recordInspection(t, "readers-history", history)
				}
			}
			task, found, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
			must(t, err)
			require.True(t, found)
			require.Equal(t, domain.TaskOpen, task.Lifecycle)
			require.Empty(t, task.PlanningResults)
			require.False(t, task.OutputReady)
			require.Contains(t, task.WaitReason, view.Exit.Reason)
			_, err = h.Replay(h.ctx, h.id)
			must(t, err)
			if tc.name == "no-findings" {
				must(t, sqlitetest.ArchiveTask(h.ctx, h.Store, h.id.Root))
				_, err = h.InspectDraft(h.ctx, h.id.Root, view.Run)
				require.ErrorIs(t, err, ErrStale)
				archived, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
				must(t, err)
				_, err = taskworkflow.New(h.Store, inert{}).Run(h.ctx, taskworkflow.Request{TaskID: h.id.Root, Command: domain.TaskRestore, RequestID: "restore", ExpectedRevision: archived.Revision})
				must(t, err)
				_, err = h.InspectDraft(h.ctx, h.id.Root, view.Run)
				require.ErrorIs(t, err, ErrStale)
				restored, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
				must(t, err)
				require.Greater(t, restored.Epoch, task.Epoch)
				require.NotContains(t, restored.WaitReason, view.Exit.Reason)
				require.NotContains(t, restored.NextAction, "accept completed")
			}
		})
	}
}

func TestRunEvidenceDraftLimit(t *testing.T) {
	for _, ref := range []string{"team.specification@1", "lab.proposal@1"} {
		t.Run(ref, func(t *testing.T) { checkDraftLimit(t, ref) })
	}
}

func checkDraftLimit(t *testing.T, ref string) {
	h := fixture(t, implementation, false)
	testReaders(t, func(_ string, data assignment) string {
		if data.Inputs["changes"] == "more" {
			return `{"content":"Verify offline and connected modes.\nAdd a reconnect test."}`
		}
		return `{"content":"Verify connected mode."}`
	})
	if ref == "lab.proposal@1" {
		source, err := os.ReadFile("../../workflow/testdata/proposal.yaml")
		must(t, err)
		_, err = h.Store.EditWorkflow(h.ctx, "project", "publish", "", flow.Definition{Ref: ref, Source: string(source)})
		must(t, err)
	}
	host := livePlanning(h, ref)
	for i := 1; i <= 3; i++ {
		for range 3 {
			advanceLive(h, host)
		}
		view := inspectStable(h)
		step := view.Steps[len(view.Steps)-1]
		require.NotNil(t, step.Guidance)
		want := flow.ChoiceEffect{Choice: "revise", Kind: "revision", NextRound: i + 1}
		if i == 3 {
			want = flow.ChoiceEffect{Choice: "revise", Kind: "end", Outcome: "exhausted", Reason: "The final draft still needed changes.", FinalRevision: true}
		}
		require.Equal(t, &flow.DecisionGuidance{Round: i, Limit: 3, Draft: true, Choices: []flow.ChoiceEffect{
			{Choice: "approve", Kind: "present"}, want, {Choice: "reject", Kind: "end", Outcome: "rejected", Reason: "The proposed specification was rejected."},
		}}, step.Guidance)
		h.restart()
		require.Equal(t, view, inspectStable(h))
		host = liveHost(h, &observedSessions{}, &feedbackSink{}, &nativeLauncher{})
		require.Equal(t, i, step.Location.Round)
		if ref == "lab.proposal@1" {
			recordInspection(t, "proposal-"+strconv.Itoa(i), view)
		} else if i == 3 {
			recordInspection(t, "draft-three", view)
		}
		must(t, h.Decide(h.ctx, h.id, h.gate("revise")))
	}
	h.restart()
	view := inspectStable(h)
	require.Equal(t, "exhausted", view.Outcome)
	require.Equal(t, ref, view.Exit.Workflow)
	require.Equal(t, "The final draft still needed changes.", view.Exit.Reason)
	if ref != "lab.proposal@1" {
		recordInspection(t, "exhausted", view)
	}
}

func TestRunEvidenceAutomation(t *testing.T) {
	for _, name := range []string{"disabled", "review-only", "merge-only", "both"} {
		t.Run(name, func(t *testing.T) {
			h := fixture(t, implementation, false)
			review := name == "review-only" || name == "both"
			merge := name == "merge-only" || name == "both"
			launch, err := flow.ResolveImplementation(implementation, "codex", "test", "default", "auto", false, false)
			must(t, err)
			rec, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{WorkflowRef: implementation, WorkflowLaunch: launch, ProjectID: "project", Kind: domain.KindWorker, Harness: domain.HarnessCodex, AutoReviewEnabled: review, Metadata: domain.SessionMetadata{WorkspacePath: h.dir}, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now})
			must(t, err)
			h.id.Root = rec.ID
			if merge {
				_, err = h.Store.SetTaskAutoMerge(h.ctx, rec.ID, true, 0)
				must(t, err)
			}
			must(t, h.Store.ProvisionWorkflow(h.ctx, rec.ID, "test", true))
			host := liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &feedbackSink{}, &nativeLauncher{})
			host.Sessions = &designLead{}
			advanceLive(h, host)
			view := inspectStable(h)
			require.Equal(t, &review, view.AutoReview)
			require.Equal(t, &merge, view.AutoMerge)
			recordInspection(t, name, view)
		})
	}
}

func TestWorkflowEndingJournal(t *testing.T) {
	exit := &flow.ExitEvidence{Workflow: "team.inventory@1", Outcome: "rejected", Location: flow.Location{Node: "$/1"}}
	changes := []flow.Transition{{Path: "$", Reason: exit.Outcome, Exit: exit}}
	const withoutOccurrence = `[{"Path":"$","Reason":"rejected","Key":""}]`
	d := flow.Decision{Transitions: slices.Clone(changes), State: flow.RunState{Exit: exit}}
	require.True(t, replayTransitions(withoutOccurrence, &d))
	require.Nil(t, d.State.Exit)
	require.Nil(t, d.Transitions[0].Exit)
	d = flow.Decision{Transitions: changes, State: flow.RunState{Exit: exit}}
	raw, err := json.Marshal(changes)
	must(t, err)
	require.True(t, replayTransitions(string(raw), &d))
	exit.Location.Node = "$/2"
	require.False(t, replayTransitions(string(raw), &d))
	exit.Reason = "Order declined."
	require.False(t, replayTransitions(withoutOccurrence, &d))
	raw, err = json.Marshal(changes)
	must(t, err)
	exit.Reason = "Order approved."
	require.False(t, replayTransitions(string(raw), &d))
}

func TestWorkflowPinnedEndings(t *testing.T) {
	child := flow.Definition{Ref: "team.inventory@1", Published: true, Source: `apiVersion: ao/v1
id: team.inventory@1
inputs: {code: Text}
outputs: {manifest: Artifact}
steps:
  - id: lookup
    transform: {key: $in.code}
  - if: {eq: [$lookup.key, missing]}
    then:
      - end: insufficient
        reason: "Unknown product."
        guidance: "Check the catalogue number."
  - end: insufficient
    reason: "Stock was not confirmed."
    guidance: "Check delivery dates."`}
	parent := flow.Definition{Ref: "team.shipping@1", Source: `apiVersion: ao/v1
id: team.shipping@1
inputs: {query: Text, attachments: "Artifact[]"}
outputs: {dispatch: Artifact}
steps:
  - id: goods
    call: team.inventory@1
    with: {code: $in.query}
  - end: {dispatch: $goods.manifest}`}
	for _, tc := range []struct{ prompt, reason, guidance string }{
		{"missing", "Unknown product.", "Check the catalogue number."},
		{"SKU42", "Stock was not confirmed.", "Check delivery dates."},
	} {
		t.Run(tc.prompt, func(t *testing.T) {
			h := fixture(t, implementation, false)
			for _, d := range []flow.Definition{child, parent} {
				_, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", flow.Definition{Ref: d.Ref, Source: d.Source})
				must(t, err)
			}
			trace, err := flow.Simulate(h.ctx, "project", []flow.Definition{child}, flow.SimulationRequest{Source: parent.Source, Prompt: tc.prompt})
			must(t, err)
			require.Equal(t, tc.reason, trace.Reason)
			host := provisionPlanning(h, parent.Ref, tc.prompt, true)
			advanceLive(h, host)
			view := inspectStable(h)
			require.Equal(t, trace.Status, view.Outcome)
			require.Equal(t, child.Ref, view.Exit.Workflow)
			require.Equal(t, trace.Exit.Reason, view.Exit.Reason)
			require.Equal(t, tc.guidance, view.Exit.Guidance)
			require.Equal(t, "$/0/then/0/call"+strings.TrimPrefix(trace.Exit.Location.Node, "$"), view.Exit.Location.Node)
			next := strings.NewReplacer(child.Ref, "team.inventory@2", tc.reason, "Newer explanation.").Replace(child.Source)
			_, err = h.Store.EditWorkflow(h.ctx, "project", "publish", "", flow.Definition{Ref: "team.inventory@2", Source: next})
			must(t, err)
			h.restart()
			require.Equal(t, view.Exit, inspectStable(h).Exit)
			history, err := h.InspectHistory(h.ctx, h.id.Root, view.Revision+1)
			must(t, err)
			require.Equal(t, view.Exit, history.Exit)
			last := history.Events[len(history.Events)-1].Changes
			require.Equal(t, view.Exit, last[len(last)-1].Exit)
			replay, err := h.Replay(h.ctx, h.id)
			must(t, err)
			require.Equal(t, view.Exit, replay[len(replay)-1].State.Exit)
			recordInspection(t, "shipping-"+tc.prompt, view)
		})
	}
}

func TestWorkflowHandlerEndingReplay(t *testing.T) {
	const root = `apiVersion: ao/v1
id: team.watch@1
inputs: {prompt: Text, files: "Artifact[]"}
outputs: {result: Settlement}
watch:
  - id: review
    event: ao.prOpened
    steps:
      - {id: check, call: team.check@1, with: {base: $event.base}}
steps:
  - {id: done, wait: ao.taskCompleted}
  - end: {result: $done}
`
	const child = `apiVersion: ao/v1
id: team.check@1
inputs: {base: Text}
outputs: {}
steps:
  - if: {eq: [$in.base, checks]}
    then:
      - {id: failure, wait: ao.ciFailure}
  - {id: gate, human: Check, with: {base: $in.base}, choices: [accept, reject]}
  - if: {eq: [$gate.choice, reject]}
    then:
      - end: rejected
        reason: Comparison declined.
  - end: {}
`
	for _, tc := range []struct {
		name, initialBase, head, base string
		reason                        string
		unrecorded                    bool
	}{
		{"retarget", "base", "A", "other", "Comparison declined.", false},
		{"retarget after CI wait", "checks", "A", "other", "Comparison declined.", false},
		{"retarget and push after CI wait", "checks", "B", "other", "Comparison declined.", false},
		{"changed head", "base", "B", "base", "Comparison declined.", false},
		{"unannotated", "base", "B", "base", "", false},
		{"without occurrence", "base", "B", "base", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := fixture(t, implementation, false)
			source := child
			if tc.reason == "" {
				source = strings.Replace(source, "        reason: Comparison declined.\n", "", 1)
			}
			plan, err := flow.Compile("team.watch@1", map[string]string{"team.watch@1": root, "team.check@1": source}, flow.SimulationRegistry())
			must(t, err)
			h.launch.Plan = plan
			h.start()
			cycle := flow.Revision(nil, "cycle", "one")
			open := func(head, base string) {
				h.observe(Observation{
					Source:   head + "/" + base,
					Subjects: []flow.Subject{cycle, flow.HeadSubject(h.view().State.Subjects, "url", head)},
					Facts:    []flow.Fact{flow.Opened(cycle, "url", head, base)},
				})
			}
			open("A", tc.initialBase)
			if tc.initialBase == "checks" {
				head := flow.HeadSubject(nil, "url", "A")
				h.observe(Observation{Source: "CI", Facts: []flow.Fact{
					flow.Evidence("ao.ciFailure", flow.Check{State: flow.Ready, PRURL: "url", HeadSHA: "A"}, "build", head),
				}})
			}
			first := h.gate("reject")
			must(t, h.Decide(h.ctx, h.id, first))
			v := h.view()
			require.Len(t, v.State.HandlerExits, 1)
			path := "$/watch/review/" + flow.Opened(cycle, "url", "A", tc.initialBase).Key()
			require.Equal(t, "rejected", v.State.Failures[path])
			if tc.initialBase == "checks" {
				require.Equal(t, []flow.Subject{flow.HeadSubject(nil, "url", "A")}, v.State.WaitSubjects[path])
			}
			if tc.unrecorded {
				// Reproduce a journal and checkpoint that only recorded the failure.
				v.State.HandlerExits = nil
				delete(v.State.OpenedBindings, path)
				raw, err := encode(v.State)
				must(t, err)
				db, err := sql.Open("sqlite", filepath.Join(h.dir, "ao.db"))
				must(t, err)
				_, err = db.ExecContext(h.ctx, "UPDATE workflow_runs SET checkpoint=? WHERE id=?", raw, h.id.ID)
				must(t, err)
				_, err = db.ExecContext(h.ctx, "UPDATE workflow_history SET transitions=json_remove(transitions, '$[#-1].Exit') WHERE run_id=? AND revision=?", h.id.ID, v.Version.Revision)
				must(t, err)
				must(t, db.Close())
			}
			h.restart()
			h.observe(Observation{Source: "unchanged"})
			require.Equal(t, "rejected", h.view().State.Failures[path])
			open(tc.head, tc.base)
			retarget := h.view()
			after := retarget.State
			require.Empty(t, after.HandlerExits)
			require.Nil(t, after.Exit)
			if tc.unrecorded {
				require.Equal(t, "rejected", after.Failures[path])
				require.Empty(t, after.Pending)
			} else {
				require.Empty(t, after.Failures)
				require.Empty(t, after.WaitSubjects[path])
				next := h.gate("accept")
				require.NotEqual(t, first.Key, next.Key)
				for _, e := range after.Pending {
					require.Equal(t, tc.base, e.Inputs["base"])
				}
				must(t, h.Decide(h.ctx, h.id, next))
				if tc.head == "A" {
					require.Equal(t, true, h.view().State.Results[path])
					open("B", tc.base)
					pushed := h.view().State
					require.Empty(t, pushed.Pending, "a push reopened the accepted handler")
					require.Equal(t, true, pushed.Results[path])
				}
			}
			replay, err := h.Replay(h.ctx, h.id)
			must(t, err)
			current := h.view()
			history := Inspection{Run: h.id.ID, Revision: current.Version.Revision}
			must(t, h.Store.WorkflowRead(h.ctx, func(q *gen.Queries) error {
				return history.history(h.ctx, q, plan, current.State, 0)
			}))
			rejected := replay[v.Version.Revision-1]
			if tc.initialBase == "checks" {
				// A base-only retarget retires the rejection. A concurrent push
				// also supersedes the CI wait and must retain its journal entry.
				require.Equal(t, tc.head != "A", slices.ContainsFunc(replay[retarget.Version.Revision-1].Transitions, func(change flow.Transition) bool {
					return change.Path == path && change.Reason == "wait_superseded"
				}))
			}
			last := history.Events[v.Version.Revision-1].Changes
			require.Equal(t, rejected.State.HandlerExits[path], last[len(last)-1].Exit)
			if tc.unrecorded {
				require.Empty(t, rejected.State.HandlerExits)
				require.Equal(t, "rejected", replay[len(replay)-1].State.Failures[path])
				require.True(t, slices.ContainsFunc(replay[len(replay)-1].Waits, func(w flow.Transition) bool {
					return w.Path == path && w.Reason == "rejected"
				}))
			} else {
				require.NotNil(t, rejected.State.HandlerExits[path])
				require.Equal(t, tc.reason, rejected.State.HandlerExits[path].Reason)
				require.Empty(t, replay[len(replay)-1].State.HandlerExits)
				require.Equal(t, true, replay[len(replay)-1].State.Results[path])
			}
		})
	}
}
