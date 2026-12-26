package workflow

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/scm"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	reviews "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

func (h *harness) delivery(c Claim) domain.CoordinationWork {
	h.Helper()
	w, ok, err := h.Store.GetCoordinationWork(h.ctx, agentRequest(c.Run, c.Effect.Key))
	must(h.T, err)
	require.True(h.T, ok)
	return w
}

// Reproduce the two review targets using the three project templates, panel
// and caller. Only the authored step policies select continuations.
func TestWorkflowPanelConversation(t *testing.T) {
	for _, tc := range []struct {
		name      string
		continued int
	}{{"fresh", 0}, {"mixed", 2}, {"reuse", 3}} {
		t.Run(tc.name, func(t *testing.T) { panelConversation(t, tc.continued) })
	}
}
func publishConversationPanel(t *testing.T, continued int) (*harness, flow.Definition) {
	h := fixture(t, implementation, false)
	must(t, h.Store.UpsertProject(h.ctx, domain.ProjectRecord{ID: "project", Path: h.dir, RepoOriginURL: "https://github.com/org/alpha.git", RegisteredAt: h.now, Config: domain.ProjectConfig{AutoReview: true, Reviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerCodex}}}}))
	raw, err := os.ReadFile("testdata/development.yaml")
	must(t, err)
	docs := strings.Split(string(raw), "---\n")
	require.Len(t, docs, 5)
	for i, ref := range []string{"lab.general-reviewer@1", "lab.context-reviewer@1", "lab.security-reviewer@1"} {
		_, err = h.Store.AgentTemplates(h.ctx, "project", flow.TemplateRequest{Operation: "publish", Ref: ref, Source: docs[i]})
		must(t, err)
	}
	const panelRef = "lab.development-review@2"
	baseline := strings.NewReplacer(panelRef, "lab.development-review@1", "lab.general-development@2", "lab.general-development@1")
	for _, d := range []flow.Definition{
		{Ref: "lab.development-review@1", Source: baseline.Replace(docs[3])},
		{Ref: "lab.general-development@1", Source: baseline.Replace(docs[4])},
	} {
		_, err = h.Store.EditWorkflow(h.ctx, "project", "publish", "", d)
		must(t, err)
	}
	panel := flow.Definition{Ref: panelRef, Source: strings.Replace(docs[3], "session: fresh", "session: reuse", continued)}
	draft, err := h.Store.EditWorkflow(h.ctx, "project", "draft", "", panel)
	must(t, err)
	h.restart()
	catalogue, err := h.Store.WorkflowDefinitions(h.ctx, "project")
	must(t, err)
	index := slices.IndexFunc(catalogue, func(d flow.Definition) bool { return d.Ref == panelRef })
	require.NotEqual(t, -1, index)
	require.Equal(t, draft.Definition.Source, catalogue[index].Source)
	_, err = h.Store.EditWorkflow(h.ctx, "project", "publish", "", catalogue[index])
	must(t, err)
	const ref = "lab.general-development@2"
	copy, err := h.Store.EditWorkflow(h.ctx, "project", "copy", implementation, flow.Definition{Ref: ref})
	must(t, err)
	parent := copy.Definition
	proposed, err := h.Store.EditWorkflow(h.ctx, "project", "replaceReview", panelRef, parent)
	must(t, err)
	require.Equal(t, panelRef, proposed.PanelWorkflow)
	require.Equal(t, []string{"correctness", "intent", "security"}, proposed.PanelRoles)
	require.Empty(t, proposed.Issues)
	require.Equal(t, "implementation", proposed.Definition.TaskType)
	// Keep the normal lead and all non-review handlers from Implementation.
	saved, err := h.Store.EditWorkflow(h.ctx, "project", "draft", "", proposed.Definition)
	must(t, err)
	published, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", saved.Definition)
	must(t, err)
	h.Store.SetWorkflowPublisherResolver(func(context.Context) (domain.WorkflowPublisher, error) { return testPublisher, nil })
	catalogue, err = h.Store.WorkflowDefinitions(h.ctx, "project")
	must(t, err)
	trace, err := flow.Simulate(h.ctx, "project", catalogue, flow.SimulationRequest{
		Published: ref, Source: published.Definition.Source, Prompt: "Review the change", Files: []string{"brief.md"},
		Scenario: "Request changes, then approve corrections",
	})
	must(t, err)
	conversations := map[string]bool{}
	assignments := map[string]bool{}
	for _, step := range trace.Steps {
		if r := step.Request; r != nil && r.Conversation != nil {
			require.Equal(t, 1, r.Attempt)
			require.Equal(t, 1+len(assignments)/3, r.ReviewRound)
			conversations[r.Conversation.Scope] = true
			assignments[r.Key] = true
		}
	}
	require.Len(t, assignments, 6)
	require.Len(t, conversations, 6-continued)
	recordInspection(t, fmt.Sprintf("try-panel-%d", continued), trace)
	if continued == 2 {
		recordInspection(t, "panel-replacement", proposed)
		recordInspection(t, "panel-draft", draft.Definition)
		recordInspection(t, "panel-parent", parent)
		recordInspection(t, "panel-saved", saved)
		recordInspection(t, "panel-published", published)
	}
	return h, published.Definition
}

func TestWorkflowConversationQueue(t *testing.T) {
	h, caller := publishConversationPanel(t, 2)
	preview, err := h.Store.EditWorkflowFor(h.ctx, "project", "preview", "", caller, &flow.ReviewerSelection{Worker: "codex"})
	must(t, err)
	require.NotEmpty(t, preview.Panel.Key)
	roster := preview.Panel.Reviewers
	require.Len(t, roster, 3)
	enabled := true
	preview, err = h.Store.EditWorkflowFor(h.ctx, "project", "preview", "", caller, &flow.ReviewerSelection{Worker: "codex", AutoReview: &enabled, Reviewers: roster})
	must(t, err)
	require.True(t, preview.Panel.Matches)
	must(t, h.Store.EnsureWorkQueue(h.ctx, "project", "lane", h.now))
	service := workqueue.New(workqueue.Deps{Store: h.Store, Now: func() time.Time { return h.now }})
	settings := domain.WorkQueueSettings{
		WorkflowRef: caller.Ref, WorkflowPanelKey: preview.Panel.Key,
		AutoReview: true, AutoMerge: true, Reviewer: roster[0], AdditionalReviewers: roster[1:],
		Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeAuto}},
		Mode: domain.SessionModeChat, TaskAgents: []domain.AgentPreset{},
	}
	edit := workqueue.ItemInput{Settings: &settings, LaneID: "lane", ClientRequestID: "mixed", Title: "Review", Prompt: "Review the change"}
	_, err = service.Create(h.ctx, "project", edit)
	require.ErrorContains(t, err, "publisher")
	settings.WorkflowPublisher = preview.WorkflowPublisher
	item, err := service.Create(h.ctx, "project", edit)
	must(t, err)
	q, _, err := h.Store.GetWorkQueue(h.ctx, "project")
	must(t, err)
	q, err = h.Store.SetWorkQueueRunning(h.ctx, "project", q.Revision, true, "ready", h.now)
	must(t, err)
	live := admitTestQueue(h, q, true, beforeTick, workspaceFixture(h))
	require.Equal(t, item.Settings.WorkflowSnapshot, live.item.Settings.WorkflowSnapshot)
	raw, err := h.Store.WorkflowGraph(h.ctx, item.Settings.WorkflowSnapshot)
	must(t, err)
	plan, err := flow.PinnedImplementation(raw, item.Settings.WorkflowSnapshot, caller.Ref, true, true)
	must(t, err)
	require.Equal(t, testPublisher, plan.Publisher())
	require.Equal(t, preview.PanelRoles, plan.PanelRoles())
	var policies, templates []string
	for _, n := range plan.Topology().Nodes {
		if n.Workflow == "lab.development-review@2" && n.Kind == "agent" {
			policies = append(policies, n.Session)
			templates = append(templates, n.Template)
		}
	}
	require.Equal(t, []string{"reuse", "reuse", "fresh"}, policies)
	require.Equal(t, []string{"lab.general-reviewer@1", "lab.context-reviewer@1", "lab.security-reviewer@1"}, templates)
	actual, err := live.host.Review.TaskReviewerSettings(h.ctx, h.id.Root)
	must(t, err)
	must(t, h.Store.CheckPanel(h.ctx, "project", plan, actual.Reviewers))
}

func conversationPanel(t *testing.T, continued int) (*harness, *Implementation, domain.PullRequest, *publication, Pin, *reviewWorkspace) {
	h, caller := publishConversationPanel(t, continued)
	ref := caller.Ref
	review := &flow.ReviewerSelection{Worker: "codex"}
	preview, err := h.Store.EditWorkflowFor(h.ctx, "project", "preview", "", caller, review)
	must(t, err)
	require.NotNil(t, preview.Panel)
	require.NotEmpty(t, preview.Panel.Key, preview.Panel.Blocker)
	if continued == 2 {
		recordInspection(t, "panel-setup-mixed", preview)
		_, err = h.Store.ResolveWorkflow(h.ctx, "project", flow.Selection{Ref: ref, Harness: "codex", Review: review, PanelKey: "stale", Publisher: preview.WorkflowPublisher})
		require.ErrorContains(t, err, "Review panel changed")
	}
	launch, err := h.Store.ResolveWorkflow(h.ctx, "project", flow.Selection{Ref: ref, Harness: "codex", Review: review, PanelKey: preview.Panel.Key, Publisher: preview.WorkflowPublisher})
	must(t, err)
	rec, _, err := h.Store.CreateClientRequestSession(h.ctx, domain.SessionRecord{
		ClientRequestID: "conversation-panel", ClientRequestHash: "launch", WorkflowRef: ref, WorkflowLaunch: launch,
		ProjectID: "project", Kind: domain.KindWorker, Harness: domain.HarnessCodex,
		AutoReviewEnabled: true, ReviewerHarness: domain.ReviewerCodex,
		Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now,
	})
	must(t, err)
	must(t, h.Store.CommitClientRequestSession(h.ctx, rec.ID))
	h.id.Root = rec.ID
	h.launch.Run, h.launch.Live = h.id, true
	must(t, h.Store.ProvisionWorkflow(h.ctx, rec.ID, "test", false))
	ws := workspaceFixture(h)
	plan, err := flow.PinnedImplementation(launch.Graph, launch.Snapshot, ref, false, false)
	must(t, err)
	h.launch.Plan = plan
	h.launch.Timeout = time.Hour
	file := h.pin("brief")
	h.launch.Pins = []Pin{file}
	h.launch.Inputs["files"] = []any{file.Ref()}
	h.now = h.now.Add(2 * time.Minute)
	pr := domain.PullRequest{SessionID: h.id.Root, Number: 1, URL: "https://github.com/org/alpha/pull/1", BaseSHA: ws.base["alpha"], Author: "owner"}
	pub := &publication{}
	panel := &Panel{Roles: plan.PanelRoles(), Publish: pub.Publish, Lookup: pub.Lookup}
	a := bindPanel(h, panel)
	target := publicationTarget{ws.provider, testPublisher, a}
	panel.Comparison, panel.checkAgent = target.comparison, target.checkAgent
	h.Reviewers, h.ReviewProvider = a.Review.TaskReviewerSettings, ws.provider
	panel.Roster, err = h.Reviewers(h.ctx, h.id.Root)
	must(t, err)
	require.NotNil(t, launch.Reviewers)
	require.Equal(t, *launch.Reviewers, panel.Roster)
	require.NoError(t, plan.CheckReviewers(panel.Roster.Reviewers))
	require.True(t, panel.valid(a.Plan))
	return h, a, pr, pub, file, ws
}

func correctionHead(t *testing.T, ws *reviewWorkspace) string {
	dir := filepath.Join(ws.root, "alpha")
	must(t, os.WriteFile(filepath.Join(dir, "file"), []byte("corrected\n"), 0600))
	sourceGit(t, dir, "commit", "-qam", "correction")
	ws.head["alpha"] = sourceGit(t, dir, "rev-parse", "HEAD")
	return ws.head["alpha"]
}

func panelConversation(t *testing.T, continued int) {
	h, a, pr, pub, file, ws := conversationPanel(t, continued)
	panel := a.Panel
	reviews.WithPublicationVerifier(func(_ context.Context, run domain.ReviewRun, id string, _ ports.SCMReviewPublicationVerifier) error {
		require.Equal(t, pr.HeadSHA, run.TargetSHA)
		return nil
	})(a.Review)

	firstHead := ws.head["alpha"]
	testReaders(t, func(prompt string, data assignment) string {
		require.Equal(t, pr.HeadSHA, data.Inputs["pr"].(flow.Record)["head"])
		if pr.HeadSHA == firstHead && strings.Contains(prompt, "Compare the implementation") {
			return `{"approved":false,"summary":"fix","requiredChanges":[{"file":"main.go","line":1,"severity":"high","description":"bug","recommendation":"fix"}],"suggestions":[]}`
		}
		return `{"approved":true,"summary":"clean","requiredChanges":[],"suggestions":[]}`
	})
	prior := map[string]domain.CoordinationWork{}
	sink := &feedbackSink{}
	h.start()
	for i, head := range []string{"A", "B"} {
		if i == 1 {
			h.restart()
			a = bindPanel(h, panel)
			target := publicationTarget{ws.provider, testPublisher, a}
			panel.Comparison, panel.checkAgent = target.comparison, target.checkAgent
			h.Reviewers, h.ReviewProvider = a.Review.TaskReviewerSettings, ws.provider
			reviews.WithPublicationVerifier(func(_ context.Context, run domain.ReviewRun, id string, _ ports.SCMReviewPublicationVerifier) error {
				require.Equal(t, pr.HeadSHA, run.TargetSHA)
				return nil
			})(a.Review)
			correctionHead(t, ws)
		}
		h.now = h.now.Add(time.Minute)
		pr.HeadSHA, pr.ReviewObservedAt, pr.UpdatedAt = ws.head["alpha"], h.now, h.now
		must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWriteReplace))
		obs, err := a.Candidates(h.ctx, h.view(), "head-"+head)
		must(t, err)
		h.observe(obs)
		h.dispatch(a)
		claims := map[string]Claim{}
		for range 3 {
			c, ok, err := h.claimOne()
			must(t, err)
			require.True(t, ok)
			claims[c.Effect.Name] = c
		}
		order := []string{"intent", "security", "correctness"}
		if i == 1 {
			order = []string{"correctness", "intent", "security"}
		}
		for _, role := range order {
			c := claims[role]
			require.Contains(t, panel.Roles, role)
			reuse := c.Effect.Session == "reuse"
			require.Equal(t, 1, c.Effect.Attempt)
			require.Empty(t, h.view().State.Replies[c.Effect.Key].Key)
			if i == 1 {
				previous := prior[role]
				h.Agents.(*controlledAgents).onAssignment = func(ctx context.Context, id domain.SessionID, key string, data assignment) {
					pin, err := h.AgentArtifact(ctx, id, key, file.Ref().ID, 0)
					if role == "intent" {
						must(t, err)
						require.Equal(t, "brief", string(pin))
					} else {
						require.ErrorContains(t, err, "not assigned")
					}
					conv, err := h.Store.ConversationForSession(ctx, id)
					must(t, err)
					msg, found, err := h.Store.ConversationMessageByClientID(ctx, conv.ID, domain.CoordinationWorkDeliveryID(previous.ID))
					must(t, err)
					require.Equal(t, reuse, found)
					if found {
						require.Contains(t, msg.Text, firstHead)
						_, err = h.AgentIO(ctx, id, previous.ID, nil)
						require.Error(t, err)
						_, err = h.AgentArtifact(ctx, id, previous.ID, file.Ref().ID, 0)
						require.Error(t, err)
					}
					t.Logf("B %s prior chat=%t assigned pins=%d", role, found, len(data.Files))
				}
			}
			must(t, h.perform(h.ctx, c, a))
			w := h.delivery(c)
			require.Equal(t, "completed", w.Outcome, w.ErrorMessage)
			require.Equal(t, "unavailable", w.WakeState)
			require.Equal(t, i, pub.writes)
			require.NotEmpty(t, h.view().State.Replies[c.Effect.Key].Result)
			require.Equal(t, role == "intent", c.Effect.AssignedArtifacts()[file.Ref().ID])
			if i == 1 {
				require.NotEqual(t, prior[role].TargetTurnID, w.TargetTurnID)
				require.NotEqual(t, prior[role].ID, w.ID)
				require.Equal(t, reuse, prior[role].TargetSessionID == w.TargetSessionID)
			}
			prior[role] = w
			t.Logf("head=%s role=%s operation=%s child=%s work=%s turn=%s outcome=%s", head, role, w.Operation, w.TargetSessionID, w.ID[:18], w.TargetTurnID[:28], w.Outcome)
		}
		h.dispatch(a)
		h.now = h.now.Add(lease + time.Second)
		h.dispatch(a)
		require.Equal(t, pr.HeadSHA, pub.saved.PR["head"])
		require.Equal(t, pr.BaseSHA, pub.saved.PR["base"])
		require.Len(t, pub.saved.Required, 1-i)
		t.Logf("pass=%s head=%s base=%s required changes=%d", head, pr.HeadSHA, pr.BaseSHA, len(pub.saved.Required))
		require.Equal(t, i+1, pub.writes)
		require.Empty(t, h.view().Commands)
		if i == 0 {
			pr.Review = domain.ReviewNone
			a.Lifecycle = lifecycle.New(h.Store, sink)
			comment := pub.receipt.Comments[0]
			for j := range 2 {
				h.now = h.now.Add(time.Second)
				pr.ReviewObservedAt = h.now
				must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, []domain.PullRequestReview{pub.receipt.Summary}, []domain.PullRequestReviewThread{{ThreadID: comment.ThreadID, Path: comment.File, Line: comment.Line}}, pub.receipt.Comments, ports.ReviewWriteReplace))
				if j == 0 {
					_, err = a.Lifecycle.ReviewFeedbackReady(h.ctx, h.id.Root, pr.URL)
					must(t, err)
				}
			}
			must(t, a.CaptureSCM(h.ctx, "feedback", scm.RecordedObservation(pr, nil)))
			must(t, h.Sweep(h.ctx, nil))
			h.dispatch(a)
			require.Len(t, sink.inputs, 1)
		}
	}
	children, err := h.Store.ListTaskAgentSessions(h.ctx, h.id.Root)
	must(t, err)
	require.Len(t, children, 6-continued)
	view := inspectStable(h)
	recordInspection(t, map[int]string{0: "panel-fresh", 2: "panel-mixed", 3: "panel-reuse"}[continued], view)
	if continued == 2 {
		var states []string
		for _, step := range view.Steps {
			if step.Conversation != nil {
				require.Equal(t, 1+len(states)/3, step.ReviewRound)
				states = append(states, step.Conversation.State)
			}
		}
		require.Equal(t, []string{"new", "new", "new", "continued", "continued", "new"}, states)
		scoped := inspectAsAgent(t, h)
		recordInspection(t, "panel-scoped", scoped)
		for _, step := range scoped.Steps {
			if step.Conversation == "continued" {
				require.Equal(t, 2, step.Round)
			}
		}

		// Observations can fill the journal without issuing another command.
		for i := range historyWindow {
			h.observe(Observation{Source: fmt.Sprintf("refresh-%d", i)})
		}
		recent := inspectStable(h)
		require.True(t, recent.Truncated)
		require.Len(t, recent.Events, historyWindow)
		require.Len(t, recent.Steps, len(view.Steps))
		for i, step := range recent.Steps {
			require.Equal(t, view.Steps[i].ReviewRound, step.ReviewRound)
		}
		older, err := h.InspectHistory(h.ctx, h.id.Root, recent.OlderBefore)
		must(t, err)
		require.NotEmpty(t, older.Steps)
		for _, step := range older.Steps {
			require.Zero(t, step.ReviewRound)
		}
	}
	h.observe(fact("taskCompleted", "Settlement", 1))
	require.Equal(t, "success", h.view().State.Outcome)
	if continued == 2 {
		recordInspection(t, "panel-complete", inspectStable(h))
	}
	t.Logf("children=%d submissions=%d feedback=%d", len(children), pub.writes, len(sink.inputs))
	require.Len(t, sink.inputs, 1)
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
}

func TestWorkflowWriterConversation(t *testing.T) {
	for _, policy := range []string{"fresh", "reuse"} {
		t.Run(policy, func(t *testing.T) { writerConversation(t, policy) })
	}
}
func writerConversation(t *testing.T, policy string) {
	reuse := policy == "reuse"
	h, a, first := claimedWriter(t, policy)
	const result = `{"content":"first draft"}`
	testReaders(t, func(string, assignment) string { return result })
	must(t, h.perform(h.ctx, first, a))
	before := h.delivery(first)
	require.Equal(t, "completed", before.Outcome)
	if reuse {
		recordInspection(t, "spec-first", inspectStable(h))
		catalogue, err := h.Store.WorkflowDefinitions(h.ctx, "project")
		must(t, err)
		for _, d := range catalogue {
			if d.Ref != "lab.specification@1" {
				continue
			}
			trace, err := flow.Simulate(h.ctx, "project", catalogue, flow.SimulationRequest{
				Published: d.Ref, Source: d.Source, Prompt: "Draft a specification", Files: []string{"brief.md"},
				Scenario: "Revise once, then approve",
			})
			must(t, err)
			recordInspection(t, "spec-definition", d)
			recordInspection(t, "try-spec", trace)
		}
	}
	revise := h.gate("revise")
	revise.Notes = "Add the missing acceptance criteria."
	must(t, h.Decide(h.ctx, h.id, revise))
	second := h.claim("specification-writer")

	h.Agents.(*controlledAgents).pauseBeforeSpawn = true
	must(t, h.perform(h.ctx, second, a))
	pending := h.delivery(second)
	require.Equal(t, "pending", pending.Phase)
	if reuse {
		require.Equal(t, "send", pending.Operation)
		require.Equal(t, before.TargetSessionID, pending.TargetSessionID)
	} else {
		require.Equal(t, "spawn", pending.Operation)
	}
	h.restart()
	agents := h.Agents.(*controlledAgents)
	agents.pauseAfterDelivery = true
	svc := coordination.New(coordination.Deps{Store: h.Store, AdmitWorkflowAgent: h.AdmitAgent, Spawner: agents, Messenger: agents})
	for range 2 {
		must(t, svc.Process(h.ctx, pending.ID))
	}
	after := h.delivery(second)
	require.Equal(t, "running", after.Phase)
	// A stale receipt lookup cannot take the claim away from the live turn.
	a.Coordinator = h.Coordinator
	must(t, h.Reconcile(h.ctx, h.id, second.Effect.Key, a))
	id := after.TargetSessionID
	scoped := h.agentScope(h.ctx, id)
	raw, err := h.AgentIO(scoped, id, after.ID, nil)
	must(t, err)
	require.Contains(t, raw, revise.Notes)
	require.Contains(t, raw, "result-"+first.Effect.Key)
	pin := second.Effect.Inputs["previous"].(flow.Ref)
	draft, err := h.AgentArtifact(scoped, id, after.ID, pin.ID, 0)
	must(t, err)
	require.Equal(t, "first draft", string(draft))
	conv, err := h.Store.ConversationForSession(h.ctx, id)
	must(t, err)
	for _, w := range []domain.CoordinationWork{before, after} {
		msg, ok, err := h.Store.ConversationMessageByClientID(h.ctx, conv.ID, domain.CoordinationWorkDeliveryID(w.ID))
		must(t, err)
		require.Equal(t, reuse || w.ID == after.ID, ok)
		if ok {
			require.Contains(t, msg.Text, "--assignment "+w.ID)
		}
	}
	payload := `{"content":"revised draft"}`
	_, err = h.AgentIO(scoped, id, before.ID, &payload)
	require.Error(t, err)
	_, err = h.AgentIO(scoped, id, after.ID, &payload)
	must(t, err)
	h.restart()
	a.Coordinator = h.Coordinator
	_, err = h.AgentIO(scoped, id, after.ID, &payload)
	must(t, err)
	must(t, h.Store.SettleTurn(h.ctx, conv.ID, after.TargetTurnID, domain.TurnStateCompleted, "", h.now))
	svc = coordination.New(coordination.Deps{Store: h.Store})
	must(t, svc.Process(h.ctx, after.ID))
	must(t, h.Reconcile(h.ctx, h.id, second.Effect.Key, a))
	require.NotEqual(t, before.TargetTurnID, after.TargetTurnID)
	require.Equal(t, before.ID, h.delivery(first).ID)
	children, err := h.Store.ListTaskAgentSessions(h.ctx, h.id.Root)
	must(t, err)
	require.Equal(t, reuse, before.TargetSessionID == after.TargetSessionID)
	require.Len(t, children, map[bool]int{true: 1, false: 2}[reuse])
	view, err := h.InspectRun(h.ctx, h.id.Root, nil)
	must(t, err)
	var recorded []*flow.Conversation
	for _, step := range view.Steps {
		if step.Conversation != nil {
			recorded = append(recorded, step.Conversation)
		}
	}
	recordInspection(t, "spec-"+policy, view)
	require.Len(t, recorded, 2)
	require.Equal(t, "new", recorded[0].State)
	require.Equal(t, reuse, recorded[0].Scope == recorded[1].Scope)
	require.Equal(t, reuse, before.ID == recorded[1].Previous)
	require.Equal(t, reuse, recorded[1].State == "continued")
	approve := h.gate("approve")
	candidate := h.view().State.Pending[h.view().Commands[0].Path].Inputs["candidate"]
	require.Equal(t, h.view().State.Results[second.Effect.Path], candidate)
	must(t, h.Decide(h.ctx, h.id, approve))
	if reuse {
		recordInspection(t, "spec-approved", inspectStable(h))
	}
	require.Equal(t, candidate, h.view().State.Pending[h.view().Commands[0].Path].Inputs["file"])
	seq, err := h.Store.LatestSeq(h.ctx)
	must(t, err)
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
	unchanged, err := h.Store.LatestSeq(h.ctx)
	must(t, err)
	require.Equal(t, seq, unchanged)
	t.Logf("notes=%q previous=%q approved=%q children=%d second=%s replay writes=0", revise.Notes, draft, "revised draft", len(children), recorded[1].State)
	must(t, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error {
		for _, w := range []domain.CoordinationWork{before, after} {
			cmd, err := q.WorkflowAgentCommand(h.ctx, w.ID)
			if err != nil {
				return err
			}
			require.Equal(t, "settled", cmd.Status)
			require.Equal(t, w.TargetTurnID, cmd.ResultTurn)
			if w.ID == before.ID {
				require.Equal(t, result, cmd.ResultJson)
			} else {
				require.Equal(t, payload, cmd.ResultJson)
			}
			t.Logf("writer child=%s work=%s turn=%s receipt=%s wake=%s", id, w.ID[:18], w.TargetTurnID[:28], cmd.Status, w.WakeState)
		}
		return nil
	}))
}

// Both versions exist throughout both turns. The binding alone grants access.
func TestWorkflowConversationPins(t *testing.T) {
	t.Run("current", func(t *testing.T) { conversationPins(t, false) })
	t.Run("changed account", func(t *testing.T) { conversationPins(t, true) })
}

func conversationPins(t *testing.T, changeAccount bool) {
	h := fixture(t, implementation, false)
	old, current := h.pin("original"), h.pin("\x00\xffreplacement")
	const ref = "lab.drafts@1"
	p, err := flow.Compile(ref, map[string]string{ref: `apiVersion: ao/v1
id: lab.drafts@1
inputs: {first: Artifact, second: Artifact}
outputs: {draft: Artifact}
agents:
  writer:
    harness: codex
    model: default
    effort: default
    instructions: Return a draft.
    inputs: {source: Artifact}
    returns: Artifact
steps:
  - repeat: 2
    initial: {source: $in.first}
    steps:
      - {id: write, agent: writer, session: reuse, prompt: Draft, with: {source: $state.source}, returns: Artifact}
      - {id: decision, human: Approve, with: {candidate: $write}, choices: [approve, revise]}
      - if: {eq: [$decision.choice, approve]}
        then:
          - end: {draft: $write}
    next: {source: $in.second}
  - end: exhausted`}, flow.SimulationRegistry())
	must(t, err)
	h.launch.Plan, err = bindTestAgents(p)
	must(t, err)
	h.launch.Inputs = flow.Record{"first": old.Ref(), "second": current.Ref()}
	h.launch.Pins = []Pin{old, current}
	h.start()
	a := bindPanel(h, nil)
	testReaders(t, func(string, assignment) string { return `{"content":"draft"}` })
	var previous string
	for _, pin := range []Pin{old, current} {
		c := h.claim("writer")
		if changeAccount && previous != "" {
			prior, _, err := h.Store.GetCoordinationWork(h.ctx, previous)
			must(t, err)
			must(t, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error {
				return q.BindSessionAgentAccount(h.ctx, gen.BindSessionAgentAccountParams{SessionID: string(prior.TargetSessionID), Provider: "codex", AccountID: "different", BoundAt: h.now})
			}))
			must(t, h.perform(h.ctx, c, a))
			require.Contains(t, h.view().State.Replies[c.Effect.Key].Failure, "account changed")
			_, found, err := h.Store.GetCoordinationWork(h.ctx, agentRequest(c.Run, c.Effect.Key))
			must(t, err)
			require.False(t, found)
			return
		}
		h.Agents.(*controlledAgents).onAssignment = func(ctx context.Context, id domain.SessionID, key string, data assignment) {
			require.Len(t, data.Files, 1)
			require.Equal(t, "plan.md", data.Files[pin.Ref().ID].Name)
			require.Equal(t, pin.Version, data.Files[pin.Ref().ID].Version)
			got, err := h.AgentArtifact(ctx, id, key, pin.Ref().ID, 0)
			must(t, err)
			require.Equal(t, pin.Content, got)
			other := old
			if previous == "" {
				other = current
			}
			_, err = h.AgentArtifact(ctx, id, key, other.Ref().ID, 0)
			require.ErrorContains(t, err, "not assigned")
			if previous != "" {
				_, err = h.AgentArtifact(ctx, id, previous, old.Ref().ID, 1)
				require.Error(t, err)
			}
		}
		must(t, h.perform(h.ctx, c, a))
		w := h.delivery(c)
		require.Equal(t, "completed", w.Outcome, w.ErrorMessage)
		if previous == "" {
			must(t, h.Decide(h.ctx, h.id, h.gate("revise")))
		}
		previous = w.ID
	}
}

type uncertainAgentMessenger struct {
	coordination.Messenger
	attempts int
}

func (m *uncertainAgentMessenger) Submit(context.Context, domain.SessionID, string, string, domain.SessionID, *domain.MessageMetadata) error {
	m.attempts++
	return coordination.ErrDeliveryUncertain
}

func refusedConversation(t *testing.T, h *harness, request string) *flow.Conversation {
	t.Helper()
	view, err := h.InspectRun(h.ctx, h.id.Root, nil)
	must(t, err)
	for _, step := range view.Steps {
		if step.AgentRequest == request {
			require.NotNil(t, step.Conversation)
			require.Equal(t, "blocked", step.Conversation.State)
			return step.Conversation
		}
	}
	t.Fatal("missing refused assignment")
	return nil
}

func TestWorkflowFollowupFences(t *testing.T) {
	for _, scenario := range []string{"unknown", "cancel", "cancel then lock", "locked", "archived", "context", "hibernated", "stopping", "paused", "queued", "queued cancel", "queued superseded", "queued effort", "queued locked", "queued locked after claim", "effort", "rollback", "branch", "branch after", "approximate replay", "truncated replay", "reset", "target changed", "ordinary", "wrong parent", "claim changed", "dispatch restart"} {
		t.Run(scenario, func(t *testing.T) {
			h, a, first := claimedWriter(t, "reuse")
			testReaders(t, func(string, assignment) string { return `{"content":"draft"}` })
			must(t, h.perform(h.ctx, first, a))
			before := h.delivery(first)
			must(t, h.Decide(h.ctx, h.id, h.gate("revise")))
			second := h.claim("specification-writer")

			h.Agents.(*controlledAgents).pauseBeforeSpawn = true
			must(t, h.perform(h.ctx, second, a))
			w := h.delivery(second)
			require.Equal(t, "pending", w.Phase)
			id := before.TargetSessionID
			if scenario == "dispatch restart" {
				ok, err := h.Store.BeginCoordinationDispatch(h.ctx, w.ID, domain.SessionModeChat, "", h.now)
				must(t, err)
				require.True(t, ok)
			}
			h.restart()
			agents := h.Agents.(*controlledAgents)
			agents.pauseAfterDelivery = true
			uncertain := &uncertainAgentMessenger{}
			deps := coordination.Deps{Store: h.Store, AdmitWorkflowAgent: h.AdmitAgent, Messenger: agents, Spawner: agents}
			switch scenario {
			case "unknown":
				deps.Messenger = uncertain
			case "cancel":
				h.observe(Observation{Source: "cancel", Stop: "cancelled"})
			case "cancel then lock":
				deps.AdmitWorkflowAgent = func(context.Context, domain.CoordinationWork) error {
					return errors.Join(coordination.ErrAssignmentRevoked, errors.New("private diagnostic"))
				}
			case "paused":
				_, err := h.Store.ReserveCooperativePause(h.ctx, domain.CooperativePause{ID: "hold", CallerSessionID: h.id.Root, TargetSessionID: id, Checkpoint: "before turn", Reason: "wait", CreatedAt: h.now})
				must(t, err)
			case "stopping":
				must(t, h.Store.SetTaskAgentStopPending(h.ctx, id, true))
			case "queued", "queued cancel", "queued superseded", "queued effort", "queued locked", "queued locked after claim":
				agents.queueOnly = true
			case "effort", "rollback", "branch", "branch after", "approximate replay", "truncated replay", "reset":
				conv, err := h.Store.ConversationForSession(h.ctx, id)
				must(t, err)
				switch scenario {
				case "effort":
					conv.Settings.ReasoningEffort = "high"
					must(t, h.Store.SetConversationSettings(h.ctx, conv.ID, conv.Settings, h.now))
				case "rollback":
					n, err := h.Store.RollbackTurns(h.ctx, conv.ID, before.TargetTurnID, h.now)
					must(t, err)
					require.Equal(t, 1, n)
				case "reset":
					must(t, h.Store.UpsertActivity(h.ctx, conv.ID, "", domain.ConversationActivity{
						ID: "reset", Kind: domain.ActivityKindSystem, Status: domain.ActivityStatusCompleted,
						ProviderItemID: domain.ConversationContextResetProviderItemID(id), Summary: "Agent context reset.",
					}, h.now))
				case "branch", "branch after", "approximate replay", "truncated replay":
					branch := domain.ConversationBranch{ID: "fork", ConversationID: conv.ID, ParentBranchID: conv.ActiveBranchID, ProviderConversationID: "new-thread"}
					if scenario == "truncated replay" || scenario == "approximate replay" {
						branch.Strategy = domain.ConversationBranchStrategyApproximateContext
						branch.ReplayTruncated = scenario == "truncated replay"
						branch.ReplayCutoffSequence = conv.LatestSequence
					}
					if scenario != "branch" {
						branch.ForkAfterTurnID, branch.ForkAfterSequence = before.TargetTurnID, conv.LatestSequence
					} else {
						branch.ReplacedTurnID = before.TargetTurnID
					}
					must(t, h.Store.CreateAndActivateConversationBranch(h.ctx, id, branch, "fork-gen", h.now))
					if scenario == "truncated replay" {
						// A subsequent exact fork cannot restore an omitted ancestor.
						branch = domain.ConversationBranch{ID: "native", ConversationID: conv.ID, ParentBranchID: branch.ID, ProviderConversationID: "after-replay", ForkAfterTurnID: before.TargetTurnID, ForkAfterSequence: conv.LatestSequence}
						must(t, h.Store.CreateAndActivateConversationBranch(h.ctx, id, branch, "native-gen", h.now))
					}
				}
				require.Equal(t, "completed", h.delivery(first).Outcome)
			case "hibernated":
				rec, ok, err := h.Store.GetSession(h.ctx, id)
				must(t, err)
				require.True(t, ok)
				ok, err = h.Store.SetSessionHibernated(h.ctx, id, rec.Revision, &h.now)
				must(t, err)
				require.True(t, ok)
			case "context":
				_, err := h.Store.MutateSessionRecord(h.ctx, id, func(r *domain.SessionRecord) (bool, error) { r.Metadata.ProviderConversationID = ""; return true, nil })
				must(t, err)
			case "archived":
				must(t, h.Store.SetTaskAgentState(h.ctx, id, true, true, h.now))
			case "locked":
				must(t, h.Store.SetTaskAgentState(h.ctx, id, true, false, h.now))
			case "ordinary":
				conv, err := h.Store.ConversationForSession(h.ctx, id)
				must(t, err)
				key := domain.CoordinationWorkDeliveryID(before.ID)
				_, err = h.Store.AppendUserMessage(h.ctx, conv.ID, id, key, domain.ConversationMessage{ID: "human", Origin: domain.MessageOriginHuman, Text: "question", ClientMessageID: "human"}, "ordinary", h.now)
				must(t, err)
				must(t, h.Store.BindTurnToProvider(h.ctx, "ordinary", "ordinary", h.now))
			case "claim changed":
				must(t, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error {
					_, err := q.ClaimWorkflowCommand(h.ctx, gen.ClaimWorkflowCommandParams{EffectKey: second.Effect.Key, Generation: second.Generation, Status: "claimed", NextStatus: "claimed"})
					return err
				}))
			case "target changed", "wrong parent":
				sibling, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{ProjectID: "project", TaskParentID: h.id.Root, Kind: domain.KindTaskAgent, Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, CreatedAt: h.now, UpdatedAt: h.now})
				must(t, err)
				other := h.agentScope(h.ctx, sibling.ID)
				_, err = h.AgentIO(other, sibling.ID, w.ID, nil)
				require.Error(t, err)
				db, err := sql.Open("sqlite", filepath.Join(h.dir, "ao.db"))
				must(t, err)
				defer db.Close()
				if scenario == "target changed" {
					_, err = db.Exec("UPDATE coordination_work_requests SET target_session_id=? WHERE id=?", sibling.ID, w.ID)
				} else {
					_, err = db.Exec("UPDATE coordination_work_requests SET caller_session_id=? WHERE id=?", h.launch.Root, w.ID)
				}
				must(t, err)
			}
			svc := coordination.New(deps)
			_, err := svc.Submit(h.ctx, coordination.Input{Operation: "send", RequestID: w.ID, CallerSessionID: h.id.Root, TargetSessionID: id, Message: "ordinary"})
			require.ErrorIs(t, err, domain.ErrCoordinationRequestConflict)
			for range 2 {
				must(t, svc.Process(h.ctx, w.ID))
			}
			got := h.delivery(second)
			if strings.HasPrefix(scenario, "queued ") {
				require.Equal(t, "running", got.Phase)
				conv, err := h.Store.ConversationForSession(h.ctx, id)
				must(t, err)
				switch scenario {
				case "queued locked":
					must(t, h.Store.SetTaskAgentState(h.ctx, id, true, false, h.now))
				case "queued locked after claim":
					batch, err := h.Store.ClaimQueuedBatch(h.ctx, conv.ID, true, 0, h.now)
					must(t, err)
					require.Len(t, batch, 1)
					must(t, h.Store.SetTaskAgentState(h.ctx, id, true, false, h.now))
					msg := ports.ChatUserMessage{Text: batch[0].Text, ClientMessageID: batch[0].ClientMessageID,
						Settings: ports.ChatTurnSettings{Model: conv.Settings.Model, Effort: conv.Settings.ReasoningEffort}}
					err = h.Store.RecordProviderInput(h.ctx, got.TargetTurnID, msg)
					require.ErrorIs(t, err, domain.ErrWorkflowTurnRevoked)
					must(t, h.Store.CancelRevokedWorkflowTurn(h.ctx, conv.ID, got.TargetTurnID, err, h.now))
				case "queued cancel":
					h.observe(Observation{Source: "cancel", Stop: "cancelled"})
				case "queued superseded":
					must(t, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error {
						return q.RetireWorkflowCommand(h.ctx, second.Effect.Key)
					}))
				case "queued effort":
					conv.Settings.ReasoningEffort = "high"
					must(t, h.Store.SetConversationSettings(h.ctx, conv.ID, conv.Settings, h.now))
				}
				h.restart()
				batch, err := h.Store.ClaimQueuedBatch(h.ctx, conv.ID, true, 0, h.now)
				require.ErrorIs(t, err, domain.ErrNoQueuedTurn)
				require.Empty(t, batch)
				turn, err := h.Store.TurnByID(h.ctx, got.TargetTurnID)
				must(t, err)
				require.Equal(t, domain.TurnStateCancelled, turn.State)
				require.Empty(t, turn.ProviderInputText)
				require.Empty(t, turn.ProviderTurnID)
				locked := strings.HasPrefix(scenario, "queued locked")
				if locked {
					must(t, h.Store.SetTaskAgentState(h.ctx, id, false, false, h.now))
					h.restart()
				}
				must(t, coordination.New(coordination.Deps{Store: h.Store}).Process(h.ctx, got.ID))
				require.Equal(t, "cancelled", h.delivery(second).Outcome)
				if scenario == "queued superseded" || locked {
					a.Coordinator = h.Coordinator
					h.now = h.now.Add(lease + time.Second)
					must(t, h.Reconcile(h.ctx, h.id, second.Effect.Key, a))
					if locked {
						require.Contains(t, turn.ErrorMessage, "locked")
						require.Equal(t, turn.ErrorMessage, refusedConversation(t, h, got.ID).Reason)
						return
					}
					must(t, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error {
						cmd, err := q.WorkflowAgentCommand(h.ctx, w.ID)
						require.Equal(t, "retired", cmd.Status)
						require.Empty(t, cmd.AgentPrevious)
						return err
					}))
				}
				return
			}
			if scenario == "queued" {
				// A queued assignment is already correlated, but cannot act
				// or be steered into another turn. Human input waits separately.
				require.NotEmpty(t, got.TargetTurnID)
				scoped := h.agentScope(h.ctx, id)
				_, err = h.AgentIO(scoped, id, w.ID, nil)
				require.Error(t, err)
				conv, err := h.Store.ConversationForSession(h.ctx, id)
				must(t, err)
				_, err = h.Store.AppendUserMessage(h.ctx, conv.ID, id, domain.CoordinationWorkDeliveryID(w.ID), domain.ConversationMessage{ID: "other", Origin: domain.MessageOriginHuman, Text: "question", ClientMessageID: "other"}, "other", h.now)
				must(t, err)
				_, err = h.Store.ClaimQueuedBatch(h.ctx, conv.ID, false, 0, h.now)
				require.ErrorIs(t, err, domain.ErrNoQueuedTurn)
				batch, err := h.Store.ClaimQueuedBatch(h.ctx, conv.ID, true, 0, h.now)
				must(t, err)
				require.Len(t, batch, 1)
				require.Equal(t, got.TargetTurnID, batch[0].TurnID)
				msg := ports.ChatUserMessage{Text: batch[0].Text, ClientMessageID: batch[0].ClientMessageID}
				// The controller snapshot can differ from durable settings.
				msg.Settings = ports.ChatTurnSettings{Model: conv.Settings.Model, Effort: "high"}
				require.ErrorContains(t, h.Store.RecordProviderInput(h.ctx, got.TargetTurnID, msg), "revoked")
				msg.Settings.Effort = conv.Settings.ReasoningEffort
				msg.Settings.Model = "changed"
				require.ErrorContains(t, h.Store.RecordProviderInput(h.ctx, got.TargetTurnID, msg), "revoked")
				msg.Settings.Model = conv.Settings.Model
				must(t, h.Store.RecordProviderInput(h.ctx, got.TargetTurnID, msg))
				return
			}
			if scenario == "dispatch restart" || scenario == "branch after" || scenario == "hibernated" {
				require.Equal(t, "running", got.Phase)
				require.NotEmpty(t, got.TargetTurnID)
				return
			}
			if scenario == "locked" || scenario == "cancel then lock" || scenario == "context" || scenario == "archived" || scenario == "stopping" || scenario == "reset" || strings.HasSuffix(scenario, " replay") {
				if scenario == "locked" || scenario == "cancel then lock" {
					// Reverse the lock state before recovering the refusal from disk.
					must(t, h.Store.SetTaskAgentState(h.ctx, id, scenario == "cancel then lock", false, h.now))
					h.restart()
				}
				a.Coordinator = h.Coordinator
				must(t, h.Reconcile(h.ctx, h.id, second.Effect.Key, a))
				problem := refusedConversation(t, h, w.ID)
				require.Equal(t, got.ErrorMessage, problem.Reason)
				if scenario == "cancel then lock" {
					require.Equal(t, "Workflow assignment revoked before delivery", got.ErrorMessage)
					return
				}
				reason := map[string]string{"locked": "locked", "archived": "archived", "stopping": "stopped"}[scenario]
				if reason == "" {
					reason = "chat context"
				}
				require.Contains(t, problem.Reason, reason)
				t.Log(problem.Reason)
				if scenario == "locked" || scenario == "context" {
					view, err := h.InspectRun(h.ctx, h.id.Root, nil)
					must(t, err)
					recordInspection(t, "spec-"+scenario, view)
				}
			}
			require.Empty(t, got.TargetTurnID)
			scoped := h.agentScope(h.ctx, id)
			for _, key := range []string{before.ID, w.ID, "", "ordinary"} {
				_, err = h.AgentIO(scoped, id, key, nil)
				require.Error(t, err)
			}
			switch scenario {
			case "ordinary", "paused":
				require.Equal(t, "pending", got.Phase)
			case "unknown":
				require.Equal(t, 1, uncertain.attempts)
				require.Equal(t, "delivery_unknown", got.Outcome)
				view, err := h.InspectRun(h.ctx, h.id.Root, nil)
				must(t, err)
				recordInspection(t, "spec-unknown", view)
				h.restart()
				must(t, coordination.New(coordination.Deps{Store: h.Store, Messenger: uncertain, AdmitWorkflowAgent: h.AdmitAgent}).Process(h.ctx, w.ID))
				require.Equal(t, 1, uncertain.attempts)
			default:
				require.Equal(t, "cancelled", got.Outcome)
			}
		})
	}
}

// Hold one real chat turn open while its review target is superseded.
// The later pass may continue the conversation only after reconciliation.
func TestWorkflowPanelConversationSuperseded(t *testing.T) {
	h, a, pr, pub, _, ws := conversationPanel(t, 3)
	reviews.WithPublicationVerifier(func(_ context.Context, run domain.ReviewRun, id string, _ ports.SCMReviewPublicationVerifier) error {
		require.Equal(t, ws.head["alpha"], run.TargetSHA)
		return nil
	})(a.Review)
	h.start()
	observe := func(head string) {
		h.now = h.now.Add(time.Minute)
		pr.HeadSHA, pr.ReviewObservedAt, pr.UpdatedAt = head, h.now, h.now
		must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWriteReplace))
		obs, err := a.Candidates(h.ctx, h.view(), "target-"+head)
		must(t, err)
		h.observe(obs)
		h.dispatch(a)
	}
	observe(ws.head["alpha"])
	old, ok, err := h.claimOne()
	must(t, err)
	require.True(t, ok)
	agents := h.Agents.(*controlledAgents)
	agents.pauseAfterDelivery = true
	must(t, h.perform(h.ctx, old, a))
	w := h.delivery(old)
	require.Equal(t, "running", w.Phase)
	pr.HeadSHA = correctionHead(t, ws)
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	h.observe(Observation{Source: "replace", Subjects: []flow.Subject{flow.HeadSubject(h.view().State.Subjects, pr.URL, pr.HeadSHA)}})
	runs, err := h.Store.ListReviewRunsBySession(h.ctx, h.id.Root)
	must(t, err)
	must(t, a.Review.RetireWorkflowPass(h.ctx, h.id.Root, runs[0].ID))
	payload := `{"approved":true,"summary":"old","requiredChanges":[],"suggestions":[]}`
	_, err = h.AgentIO(h.agentScope(h.ctx, w.TargetSessionID), w.TargetSessionID, w.ID, &payload)
	require.Error(t, err)
	observe(pr.HeadSHA)
	agents.pauseAfterDelivery = false
	testReaders(t, func(_ string, data assignment) string {
		require.Equal(t, pr.HeadSHA, data.Inputs["pr"].(flow.Record)["head"])
		return strings.Replace(payload, "old", "current", 1)
	})
	for range 2 {
		h.dispatch(a)
	}
	_, ok, err = h.claimOne()
	must(t, err)
	require.False(t, ok)
	require.Zero(t, pub.writes)
	recordInspection(t, "panel-busy", inspectStable(h))
	conv, err := h.Store.ConversationForSession(h.ctx, w.TargetSessionID)
	must(t, err)
	must(t, h.Store.SettleTurn(h.ctx, conv.ID, w.TargetTurnID, domain.TurnStateCompleted, "", h.now))
	must(t, coordination.New(coordination.Deps{Store: h.Store}).Process(h.ctx, w.ID))
	must(t, h.Reconcile(h.ctx, h.id, old.Effect.Key, a))
	next := h.claim(old.Effect.Name)
	must(t, h.perform(h.ctx, next, a))
	second := h.delivery(next)
	require.Equal(t, w.TargetSessionID, second.TargetSessionID)
	require.NotEqual(t, w.TargetTurnID, second.TargetTurnID)
	require.Equal(t, 1, next.Effect.Attempt)
	require.Equal(t, "completed", second.Outcome)
	h.dispatch(a)
	require.Equal(t, 1, pub.writes)
	require.NotContains(t, pub.saved.Body, "old")
	h.now = h.now.Add(lease + time.Second)
	h.dispatch(a)
	t.Log("A submission revoked, B siblings progressed, same child resumed after settlement, only B submitted")
	pr.URL = "https://github.com/org/beta/pull/1"
	pr.BaseSHA = ws.base["beta"]
	observe(ws.head["beta"])
	testReaders(t, func(_ string, data assignment) string {
		require.Equal(t, "org/beta", data.Inputs["pr"].(flow.Record)["repository"])
		return payload
	})
	for range 3 {
		c, ok, err := h.claimOne()
		must(t, err)
		require.True(t, ok)
		must(t, h.perform(h.ctx, c, a))
		require.Equal(t, "spawn", h.delivery(c).Operation)
	}
	children, err := h.Store.ListTaskAgentSessions(h.ctx, h.id.Root)
	must(t, err)
	require.Len(t, children, 6)
	view := inspectStable(h)
	recordInspection(t, "separate-prs", view)
	var separate int
	for _, step := range view.Steps {
		if step.Conversation != nil && slices.ContainsFunc(step.Subjects, func(subject RunSubject) bool { return subject.PR == pr.URL }) {
			require.Equal(t, 1, step.ReviewRound)
			require.Equal(t, "new", step.Conversation.State)
			require.Empty(t, step.Conversation.Previous)
			separate++
		}
	}
	require.Equal(t, 3, separate)
	t.Log("same PR number in another repository started three distinct conversations")
}

// Head C must be able to resume the last completed turn when B was
// definitively never dispatched, even if Chat acknowledged its queue entry.
func TestWorkflowPanelUnsent(t *testing.T) {
	for _, scenario := range []string{"queued superseded", "locked before launch", "locked after reservation", "revoked after claim", "uncertain claim", "cancelled after input",
		"interrupted before claim", "interrupted after claim", "interrupted after input"} {
		t.Run(scenario, func(t *testing.T) {
			h, a, pr, _, _, ws := conversationPanel(t, 3)
			testReaders(t, func(string, assignment) string {
				return `{"approved":true,"summary":"clean","requiredChanges":[],"suggestions":[]}`
			})
			h.start()
			observe := func(label string) {
				t.Helper()
				h.now = h.now.Add(time.Minute)
				if label != "A" {
					dir := filepath.Join(ws.root, "alpha")
					sourceGit(t, dir, "commit", "--allow-empty", "-qm", label)
					ws.head["alpha"] = sourceGit(t, dir, "rev-parse", "HEAD")
				}
				pr.HeadSHA, pr.ReviewObservedAt, pr.UpdatedAt = ws.head["alpha"], h.now, h.now
				must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWriteReplace))
				if label != "A" {
					h.observe(Observation{Source: "replace-" + label, Subjects: []flow.Subject{flow.HeadSubject(h.view().State.Subjects, pr.URL, pr.HeadSHA)}})
					must(t, a.retireObsolete(h.ctx))
				}
				obs, err := a.Candidates(h.ctx, h.view(), "target-"+label)
				must(t, err)
				h.observe(obs)
				h.dispatch(a)
			}
			observe("A")
			first, ok, err := h.claimOne()
			must(t, err)
			require.True(t, ok)
			must(t, h.perform(h.ctx, first, a))
			before := h.delivery(first)
			require.Equal(t, "completed", before.Outcome)
			id := before.TargetSessionID
			observe("B")
			second := h.claim(first.Effect.Name)
			agents := h.Agents.(*controlledAgents)
			interrupted := strings.HasPrefix(scenario, "interrupted")
			afterInput := strings.HasSuffix(scenario, "after input")
			claimed := scenario == "revoked after claim" || scenario == "uncertain claim" || scenario == "interrupted after claim"
			agents.queueOnly = scenario == "queued superseded" || scenario == "interrupted before claim" || claimed
			agents.pauseBeforeSpawn = scenario == "locked after reservation"
			agents.pauseAfterDelivery = true
			if scenario == "locked before launch" {
				must(t, h.Store.SetTaskAgentState(h.ctx, id, true, false, h.now))
			}
			must(t, h.perform(h.ctx, second, a))
			agents.queueOnly, agents.pauseAfterDelivery, agents.pauseBeforeSpawn = false, false, false
			if strings.HasPrefix(scenario, "locked") {
				if scenario == "locked after reservation" {
					w := h.delivery(second)
					require.Equal(t, "pending", w.Phase)
					must(t, h.Store.SetTaskAgentState(h.ctx, id, true, false, h.now))
					svc := coordination.New(coordination.Deps{Store: h.Store, AdmitWorkflowAgent: h.AdmitAgent, Messenger: agents})
					must(t, svc.Process(h.ctx, w.ID))
					cancelled := h.delivery(second)
					require.Equal(t, "cancelled", cancelled.Outcome)
					require.Empty(t, cancelled.TargetTurnID)
					must(t, h.Store.SetTaskAgentState(h.ctx, id, false, false, h.now))
					h.now = h.now.Add(lease + time.Second)
					must(t, h.Reconcile(h.ctx, h.id, second.Effect.Key, a))
					must(t, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error {
						cmd, err := q.WorkflowAgentCommand(h.ctx, w.ID)
						if err != nil {
							return err
						}
						require.False(t, cmd.Superseded)
						require.Equal(t, "settled", cmd.Status)
						require.NotEmpty(t, cmd.Receipt)
						require.Empty(t, cmd.AgentPrevious)
						require.Zero(t, cmd.AgentGeneration)
						return nil
					}))
				} else {
					_, found, err := h.Store.GetCoordinationWork(h.ctx, agentRequest(h.id, second.Effect.Key))
					must(t, err)
					require.False(t, found)
					must(t, h.Store.SetTaskAgentState(h.ctx, id, false, false, h.now))
				}
				view, err := h.InspectRun(h.ctx, h.id.Root, nil)
				must(t, err)
				var reason string
				for _, step := range view.Steps {
					if step.Conversation != nil && step.Conversation.State == "blocked" {
						reason = step.Conversation.Reason
					}
				}
				require.Contains(t, reason, "locked")
				observe("C")
			} else {
				w := h.delivery(second)
				require.Equal(t, "running", w.Phase)
				require.NotEmpty(t, w.TargetTurnID)
				require.NotNil(t, w.AcceptedAt)
				conv, err := h.Store.ConversationForSession(h.ctx, id)
				must(t, err)
				var msg ports.ChatUserMessage
				if claimed {
					batch, err := h.Store.ClaimQueuedBatch(h.ctx, conv.ID, true, 0, h.now)
					must(t, err)
					require.Len(t, batch, 1)
					require.Equal(t, w.TargetTurnID, batch[0].TurnID)
					msg = ports.ChatUserMessage{Text: batch[0].Text, ClientMessageID: batch[0].ClientMessageID, Settings: ports.ChatTurnSettings{Model: conv.Settings.Model, Effort: conv.Settings.ReasoningEffort}}
				}
				state := domain.TurnStateCancelled
				if interrupted {
					// Lock shuts down the controller and interrupts its queued turns.
					state = domain.TurnStateInterrupted
					must(t, h.Store.SetTaskAgentState(h.ctx, id, true, false, h.now))
					if afterInput {
						must(t, h.Store.SettleTurn(h.ctx, conv.ID, w.TargetTurnID, state, "stop", h.now))
					}
					must(t, h.Store.CancelQueuedTurns(h.ctx, conv.ID, h.now, h.now))
					h.now = h.now.Add(lease + time.Second)
				} else {
					observe("C")
				}
				switch scenario {
				case "revoked after claim":
					err = h.Store.RecordProviderInput(h.ctx, w.TargetTurnID, msg)
					require.ErrorIs(t, err, domain.ErrWorkflowTurnRevoked)
					must(t, h.Store.CancelRevokedWorkflowTurn(h.ctx, conv.ID, w.TargetTurnID, err, h.now))
				case "uncertain claim":
					must(t, h.Store.SettleTurnByID(h.ctx, w.TargetTurnID, domain.TurnStateCancelled, "cancel", h.now))
				case "queued superseded":
					_, err = h.Store.ClaimQueuedBatch(h.ctx, conv.ID, true, 0, h.now)
					require.ErrorIs(t, err, domain.ErrNoQueuedTurn)
				case "cancelled after input":
					require.Error(t, h.Store.CancelRevokedWorkflowTurn(h.ctx, conv.ID, w.TargetTurnID, domain.ErrWorkflowTurnRevoked, h.now))
					must(t, h.Store.SettleTurn(h.ctx, conv.ID, w.TargetTurnID, domain.TurnStateCancelled, "cancel", h.now))
				}
				turn, err := h.Store.TurnByID(h.ctx, w.TargetTurnID)
				must(t, err)
				require.Equal(t, state, turn.State)
				require.Equal(t, afterInput, turn.ProviderInputText != "")
				must(t, coordination.New(coordination.Deps{Store: h.Store}).Process(h.ctx, w.ID))
				require.Equal(t, string(state), h.delivery(second).Outcome)
				must(t, h.Reconcile(h.ctx, h.id, second.Effect.Key, a))
				if interrupted {
					resumeInterruptedReviewer(t, h, w, conv.ID, before.ID, claimed || afterInput)
					observe("C")
				}
			}
			for range 3 {
				c, ok, err := h.claimOne()
				must(t, err)
				require.True(t, ok)
				if c.Effect.Name != first.Effect.Name {
					must(t, h.perform(h.ctx, c, a))
					continue
				}
				must(t, h.perform(h.ctx, c, a))
				work, found, err := h.Store.GetCoordinationWork(h.ctx, agentRequest(h.id, c.Effect.Key))
				must(t, err)
				if afterInput || scenario == "uncertain claim" || scenario == "interrupted after claim" {
					require.False(t, found)
					t.Log("C blocked from reusing an uncertain or dispatched turn")
					return
				}
				require.True(t, found, "C should resume A")
				if interrupted {
					b := h.delivery(second)
					require.Equal(t, "interrupted", b.Outcome)
					require.NotEqual(t, b.TargetTurnID, work.TargetTurnID)
					turn, err := h.Store.TurnByID(h.ctx, b.TargetTurnID)
					must(t, err)
					require.Empty(t, turn.ProviderInputText)
					require.Empty(t, turn.ProviderTurnID)
				}
				require.Equal(t, "completed", work.Outcome)
				require.Equal(t, "send", work.Operation)
				require.Equal(t, id, work.TargetSessionID)
				require.NotEqual(t, before.TargetTurnID, work.TargetTurnID)
				must(t, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error {
					cmd, err := q.WorkflowAgentCommand(h.ctx, work.ID)
					require.Equal(t, before.ID, cmd.AgentPrevious)
					return err
				}))
				t.Log("C completed on A’s agent with A as predecessor and a distinct turn")
				return
			}
			t.Fatal("missing reviewer on C")
		})
	}
}

func resumeInterruptedReviewer(t *testing.T, h *harness, w domain.CoordinationWork, conversation, previous string, keepBinding bool) {
	t.Helper()
	id := w.TargetSessionID
	must(t, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error {
		cmd, err := q.WorkflowAgentCommand(h.ctx, w.ID)
		if err != nil {
			return err
		}
		require.Equal(t, "settled", cmd.Status)
		var receipt flow.Response
		must(t, decode(cmd.Receipt, &receipt))
		require.Contains(t, receipt.Failure, "interrupted")
		if keepBinding {
			require.Equal(t, previous, cmd.AgentPrevious)
			require.NotZero(t, cmd.AgentGeneration)
		} else {
			require.Empty(t, cmd.AgentPrevious)
			require.Zero(t, cmd.AgentGeneration)
		}
		return nil
	}))
	must(t, h.Store.SetTaskAgentState(h.ctx, id, false, false, h.now))
	_, err := h.Store.ClaimQueuedBatch(h.ctx, conversation, true, 0, h.now)
	require.ErrorIs(t, err, domain.ErrNoQueuedTurn)
	// Unlock alone must not clear the stop. Resume with a human turn.
	held, err := h.Store.WorkflowLeadHeld(h.ctx, id)
	must(t, err)
	require.True(t, held)
	resume := domain.ConversationMessage{ID: "resume", Origin: domain.MessageOriginHuman, Text: "Continue", ClientMessageID: "resume"}
	_, err = h.Store.AppendUserMessage(h.ctx, conversation, id, domain.CoordinationWorkDeliveryID(w.ID), resume, "resume", h.now)
	must(t, err)
	must(t, h.Store.BindTurnToProvider(h.ctx, "resume", "resume", h.now))
	must(t, h.Store.SettleTurn(h.ctx, conversation, "resume", domain.TurnStateCompleted, "", h.now))
	held, err = h.Store.WorkflowLeadHeld(h.ctx, id)
	must(t, err)
	require.False(t, held)
	t.Logf("B receipt retained, binding retained=%t, queue empty after unlock, stop cleared by human turn", keepBinding)
}
