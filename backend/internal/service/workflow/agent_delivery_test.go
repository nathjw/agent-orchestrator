package workflow

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/scm"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	reviews "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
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
// and caller. The compiler still only accepts fresh. Only this test supplies
// predecessors, after the replacement comparison has its own reservation.
func TestWorkflowPanelConversation(t *testing.T) {
	h := fixture(t, implementation, false)
	raw, err := os.ReadFile("testdata/development.yaml")
	must(t, err)
	docs := strings.Split(string(raw), "---\n")
	require.Len(t, docs, 5)
	reg := flow.SimulationRegistry()
	reg.Templates = map[string]string{"lab.general-reviewer@1": docs[0], "lab.context-reviewer@1": docs[1], "lab.security-reviewer@1": docs[2]}
	plan, err := flow.Compile("lab.general-development@2", map[string]string{"lab.development-review@2": docs[3], "lab.general-development@2": docs[4]}, reg)
	must(t, err)
	settings := map[string]flow.TaskAgentSettings{}
	for _, name := range plan.PanelRoles() {
		r := plan.PanelRole(name)
		settings[plan.PanelAgentKey(name)] = flow.TaskAgentSettings{Model: r.Model, Effort: r.Effort}
	}
	h.launch.Plan, err = plan.WithAgents(settings, testPublisher)
	must(t, err)
	h.launch.Timeout = time.Hour
	file := h.pin("brief")
	h.launch.Pins = []Pin{file}
	h.launch.Inputs["files"] = []any{file.Ref()}
	h.now = h.now.Add(2 * time.Minute)
	_, err = h.Store.SetSessionAutoReview(h.ctx, h.id.Root, true, h.now)
	must(t, err)
	pr := domain.PullRequest{SessionID: h.id.Root, Number: 1, URL: "https://github.com/org/repo/pull/1", BaseSHA: "base", Author: "owner"}
	pub := &publication{}
	panel := &Panel{Roles: plan.PanelRoles(), Publish: pub.Publish, Lookup: pub.Lookup, Comparison: func(_ context.Context, c flow.Check) (flow.Record, error) {
		return flow.Record{"url": c.PRURL, "head": c.HeadSHA, "repository": "org/repo", "base": "base"}, nil
	}}
	a := bindPanel(h, panel)
	reviews.WithPublicationVerifier(func(_ context.Context, run domain.ReviewRun, id string, _ ports.SCMReviewPublicationVerifier) error {
		require.Equal(t, pr.HeadSHA, run.TargetSHA)
		return nil
	})(a.Review)
	panel.Roster, err = a.Review.TaskReviewerSettings(h.ctx, h.id.Root)
	must(t, err)
	primary := panel.Roster.Reviewers[0].ID
	panel.Roster.Reviewers = []domain.TaskReviewer{{ID: primary, Harness: domain.ReviewerCodex}, {ID: "intent", Harness: domain.ReviewerCodex}, {ID: "security", Harness: domain.ReviewerCodex, AgentConfig: domain.AgentConfig{Model: "gpt-6.3-astra", Effort: "high"}}}
	_, err = a.Review.SaveTaskReviewerSettings(h.ctx, h.id.Root, panel.Roster)
	must(t, err)
	require.True(t, panel.valid(a.Plan))
	testReaders(t, func(prompt string, data assignment) string {
		require.Equal(t, pr.HeadSHA, data.Inputs["pr"].(flow.Record)["head"])
		if pr.HeadSHA == "A" && strings.Contains(prompt, "Compare the implementation") {
			return `{"approved":false,"summary":"fix","requiredChanges":[{"file":"main.go","line":1,"severity":"high","description":"bug","recommendation":"fix"}],"suggestions":[]}`
		}
		return `{"approved":true,"summary":"clean","requiredChanges":[],"suggestions":[]}`
	})
	prior := map[string]domain.CoordinationWork{}
	sink := &feedbackSink{}
	h.start()
	for i, head := range []string{"A", "B"} {
		h.now = h.now.Add(time.Minute)
		pr.HeadSHA, pr.ReviewObservedAt, pr.UpdatedAt = head, h.now, h.now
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
		for _, role := range []string{"intent", "security", "correctness"} {
			c := claims[role]
			require.Contains(t, panel.Roles, role)
			if i == 1 && role != "security" {
				if role == "intent" {
					wrong := c
					wrong.previousAgent = prior["correctness"].ID
					out := a.Execute(h.ctx, wrong)
					require.Contains(t, out.Failure, "previous workflow assignment")
					_, found, err := h.Store.GetCoordinationWork(h.ctx, agentRequest(c.Run, c.Effect.Key))
					must(t, err)
					require.False(t, found)
				}
				c.previousAgent = prior[role].ID
			}
			if i == 1 {
				previous := prior[role]
				h.Agents.(*controlledAgents).onAssignment = func(ctx context.Context, id domain.SessionID, key string, data assignment) {
					conv, err := h.Store.ConversationForSession(ctx, id)
					must(t, err)
					msg, found, err := h.Store.ConversationMessageByClientID(ctx, conv.ID, domain.CoordinationWorkDeliveryID(previous.ID))
					must(t, err)
					require.Equal(t, role != "security", found)
					if found {
						require.Contains(t, msg.Text, `"head":"A"`)
						_, err = h.AgentIO(ctx, id, previous.ID, nil)
						require.Error(t, err)
					}
				}
			}
			must(t, h.perform(h.ctx, c, a))
			w := h.delivery(c)
			require.Equal(t, "completed", w.Outcome, w.ErrorMessage)
			require.Equal(t, "unavailable", w.WakeState)
			if i == 1 {
				require.NotEqual(t, prior[role].TargetTurnID, w.TargetTurnID)
				require.NotEqual(t, prior[role].ID, w.ID)
				require.Equal(t, role != "security", prior[role].TargetSessionID == w.TargetSessionID)
			}
			prior[role] = w
			t.Logf("head=%s role=%s operation=%s child=%s work=%s turn=%s outcome=%s", head, role, w.Operation, w.TargetSessionID, w.ID[:18], w.TargetTurnID[:28], w.Outcome)
		}
		h.dispatch(a)
		h.now = h.now.Add(lease + time.Second)
		h.dispatch(a)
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
	require.Len(t, children, 4)
	require.Len(t, sink.inputs, 1)
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
}

func TestWorkflowWriterConversation(t *testing.T) {
	h, a, first := claimedReader(t)
	const result = `{"content":"first draft"}`
	testReaders(t, func(string, assignment) string { return result })
	must(t, h.perform(h.ctx, first, a))
	before := h.delivery(first)
	require.Equal(t, "completed", before.Outcome)
	revise := h.gate("revise")
	must(t, h.Decide(h.ctx, h.id, revise))
	second := h.claim("specification-writer")
	second.previousAgent = before.ID
	h.Agents.(*controlledAgents).pauseBeforeSpawn = true
	must(t, h.perform(h.ctx, second, a))
	pending := h.delivery(second)
	require.Equal(t, "pending", pending.Phase)
	require.Equal(t, "send", pending.Operation)
	require.Equal(t, before.TargetSessionID, pending.TargetSessionID)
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
	conv, err := h.Store.ConversationForSession(h.ctx, id)
	must(t, err)
	for _, w := range []domain.CoordinationWork{before, after} {
		msg, ok, err := h.Store.ConversationMessageByClientID(h.ctx, conv.ID, domain.CoordinationWorkDeliveryID(w.ID))
		must(t, err)
		require.True(t, ok)
		require.Contains(t, msg.Text, "--assignment "+w.ID)
	}
	payload := result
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
	require.Len(t, children, 1)
	require.Equal(t, domain.CoordinationWorkDeliveryID(before.ID), children[0].ClientRequestID)
	must(t, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error {
		for _, w := range []domain.CoordinationWork{before, after} {
			cmd, err := q.WorkflowAgentCommand(h.ctx, w.ID)
			if err != nil {
				return err
			}
			require.Equal(t, "settled", cmd.Status)
			require.Equal(t, w.TargetTurnID, cmd.ResultTurn)
			require.Equal(t, result, cmd.ResultJson)
			t.Logf("writer child=%s work=%s turn=%s receipt=%s wake=%s", id, w.ID[:18], w.TargetTurnID[:28], cmd.Status, w.WakeState)
		}
		return nil
	}))
}

// Both versions exist throughout both turns. The binding alone grants access.
func TestWorkflowConversationPins(t *testing.T) {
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
      - {id: write, agent: writer, session: fresh, prompt: Draft, with: {source: $state.source}, returns: Artifact}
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
		c.previousAgent = previous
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

func TestWorkflowFollowupFences(t *testing.T) {
	for _, scenario := range []string{"unknown", "cancel", "locked", "stopping", "paused", "queued", "queued cancel", "queued superseded", "queued effort", "effort", "rollback", "branch", "branch after", "target changed", "ordinary", "wrong parent", "claim changed", "dispatch restart"} {
		t.Run(scenario, func(t *testing.T) {
			h, a, first := claimedReader(t)
			testReaders(t, func(string, assignment) string { return `{"content":"draft"}` })
			must(t, h.perform(h.ctx, first, a))
			before := h.delivery(first)
			must(t, h.Decide(h.ctx, h.id, h.gate("revise")))
			second := h.claim("specification-writer")
			second.previousAgent = before.ID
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
			case "paused":
				_, err := h.Store.ReserveCooperativePause(h.ctx, domain.CooperativePause{ID: "hold", CallerSessionID: h.id.Root, TargetSessionID: id, Checkpoint: "before turn", Reason: "wait", CreatedAt: h.now})
				must(t, err)
			case "stopping":
				must(t, h.Store.SetTaskAgentStopPending(h.ctx, id, true))
			case "queued", "queued cancel", "queued superseded", "queued effort":
				agents.queueOnly = true
			case "effort", "rollback", "branch", "branch after":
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
				case "branch", "branch after":
					branch := domain.ConversationBranch{ID: "fork", ConversationID: conv.ID, ParentBranchID: conv.ActiveBranchID, ProviderConversationID: "new-thread"}
					if scenario == "branch after" {
						branch.ForkAfterTurnID, branch.ForkAfterSequence = before.TargetTurnID, conv.LatestSequence
					} else {
						branch.ReplacedTurnID = before.TargetTurnID
					}
					must(t, h.Store.CreateAndActivateConversationBranch(h.ctx, id, branch, "fork-gen", h.now))
				}
				require.Equal(t, "completed", h.delivery(first).Outcome)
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
				must(t, coordination.New(coordination.Deps{Store: h.Store}).Process(h.ctx, got.ID))
				require.Equal(t, "cancelled", h.delivery(second).Outcome)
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
			if scenario == "dispatch restart" || scenario == "branch after" {
				require.Equal(t, "running", got.Phase)
				require.NotEmpty(t, got.TargetTurnID)
				return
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
				h.restart()
				must(t, coordination.New(coordination.Deps{Store: h.Store, Messenger: uncertain, AdmitWorkflowAgent: h.AdmitAgent}).Process(h.ctx, w.ID))
				require.Equal(t, 1, uncertain.attempts)
			default:
				require.Equal(t, "cancelled", got.Outcome)
			}
		})
	}
}
