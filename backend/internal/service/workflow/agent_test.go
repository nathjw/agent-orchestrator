package workflow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

func (h *harness) agentScope(ctx context.Context, id domain.SessionID) context.Context {
	h.Helper()
	rec, found, err := h.Store.GetSession(ctx, id)
	must(h.T, err)
	require.True(h.T, found)
	return caller.WithAgentIdentity(ctx, string(id), string(rec.ProjectID), rec.CreatedAt.UTC().Format(time.RFC3339Nano))
}

// Interrupt after the host claimed a real published role. Tests choose how
// far the receiver got before losing the scheduler's acknowledgement.
func claimedReader(t *testing.T) (*harness, *Implementation, Claim) {
	t.Helper()
	return claimedWriter(t, "fresh")
}

func claimedWriter(t *testing.T, policy string) (*harness, *Implementation, Claim) {
	t.Helper()
	h := fixture(t, implementation, false)
	ref := "team.specification@1"
	if policy == "reuse" {
		for _, d := range flow.ExampleDefinitions() {
			if d.Ref == ref {
				ref = "lab.specification@1"
				d.Source = strings.ReplaceAll(strings.Replace(d.Source, d.Ref, ref, 1), "session: fresh", "session: reuse")
				d.Document, d.Ref = "", ref
				_, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", d)
				must(t, err)
				break
			}
		}
	}
	host := livePlanning(h, ref)
	host.scheduleReader = func(func() error) {}
	advanceLive(h, host)
	owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
	must(t, err)
	a, err := host.receiver(h.ctx, owner)
	must(t, err)
	v := h.view()
	if len(v.Commands) != 1 || v.Commands[0].Status != "claimed" {
		t.Fatal(v.Commands)
	}
	cmd := v.Commands[0]
	e, err := request(cmd)
	must(t, err)
	return h, a, Claim{Run: h.id, Version: v.Version, Effect: e, Generation: cmd.Generation}
}

func testAgentSettings(_ context.Context, _ domain.ProjectID, r flow.Role) (flow.TaskAgentSettings, error) {
	return flow.TaskAgentSettings{Model: r.Model, Effort: r.Effort}, nil
}
func bindTestAgents(p flow.Plan) (flow.Plan, error) {
	settings := map[string]flow.TaskAgentSettings{}
	for _, r := range p.Readers() {
		settings[r.Key()] = flow.TaskAgentSettings{}
	}
	return p.WithAgents(settings, testPublisher)
}

var responses sync.Map

func testReaders(t *testing.T, fn func(string, assignment) string) {
	responses.Store(t, fn)
	t.Cleanup(func() { responses.Delete(t) })
}

// Only the harness is controlled. Exercise the ordinary coordinator,
// conversation tables, caller scope, validation and turn-end observation.
type controlledAgents struct {
	onDelivery         func()
	onAssignment       func(context.Context, domain.SessionID, string, assignment)
	correctSubmission  func(string, assignment) string
	queueOnly          bool
	pauseAfterDelivery bool
	pauseBeforeSpawn   bool
	beforeAcceptance   context.CancelFunc
	*harness
	coordination.Messenger
}

func (a *controlledAgents) SubmitWorkflowAgent(ctx context.Context, in coordination.Input) (domain.CoordinationWork, error) {
	admit := a.AdmitAgent
	if a.pauseBeforeSpawn {
		admit = func(context.Context, domain.CoordinationWork) error { return coordination.ErrDeliveryDeferred }
	}
	svc := coordination.New(coordination.Deps{Store: a.Store, Spawner: a, Messenger: a, AdmitWorkflowAgent: admit})
	return svc.SubmitWorkflowAgent(ctx, in)
}
func (a *controlledAgents) Spawn(ctx context.Context, cfg ports.SpawnConfig) (domain.Session, int, int, error) {
	root, ok, err := a.Store.GetSession(ctx, cfg.TaskParentID)
	if err != nil || !ok || root.ID != cfg.ParentSessionID || !cfg.PinNewSessionAccount {
		return domain.Session{}, 0, 0, ErrStale
	}
	rec, _, err := a.Store.CreateClientRequestSession(ctx, domain.SessionRecord{ProjectID: root.ProjectID, TaskParentID: root.ID, Mode: cfg.RequestedMode, Kind: domain.KindTaskAgent, Harness: cfg.Harness, ClientRequestID: cfg.ClientRequestID, ClientRequestHash: cfg.ClientRequestHash, Metadata: domain.SessionMetadata{ProviderConversationID: "thread-" + cfg.ClientRequestID, WorkspacePath: root.Metadata.WorkspacePath, Model: cfg.AgentConfig.Model, Effort: cfg.AgentConfig.Effort}, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: a.now}, CreatedAt: a.now, UpdatedAt: a.now})
	if err != nil {
		return domain.Session{}, 0, 0, err
	}
	return domain.Session{SessionRecord: rec}, 0, 0, a.Store.CommitClientRequestSession(ctx, rec.ID)
}
func (a *controlledAgents) Submit(ctx context.Context, id domain.SessionID, prompt, key string, sender domain.SessionID, meta *domain.MessageMetadata) error {
	if a.onDelivery != nil {
		a.onDelivery()
	}
	if id == a.id.Root {
		return errors.New("unexpected lead wake")
	}
	conv, err := a.Store.CreateConversation(ctx, key, domain.ConversationScopeSession, "", id, a.now)
	if err != nil {
		return err
	}
	if conv.ID == key {
		rec, _, err := a.Store.GetSession(ctx, id)
		if err != nil {
			return err
		}
		conv.Settings = domain.ConversationSettings{Model: rec.Metadata.Model, ReasoningEffort: rec.Metadata.Effort}
		if err = a.Store.SetConversationSettings(ctx, conv.ID, conv.Settings, a.now); err != nil {
			return err
		}
	}
	if err = a.Store.ClaimChatControllerGeneration(ctx, id, key); err != nil {
		return err
	}
	turn := "turn-" + key
	_, err = a.Store.AppendUserMessage(ctx, conv.ID, id, key, domain.ConversationMessage{ID: "msg-" + key, Origin: domain.MessageOriginAutomation, Text: prompt, ClientMessageID: key, SenderSessionID: string(sender), MessageMetadata: meta}, turn, a.now)
	if err != nil {
		return err
	}
	if a.queueOnly {
		return nil
	}
	msg := ports.ChatUserMessage{Text: prompt, ClientMessageID: key, Settings: ports.ChatTurnSettings{Model: conv.Settings.Model, Effort: conv.Settings.ReasoningEffort}}
	if err = a.Store.RecordProviderInput(ctx, turn, msg); err != nil {
		return err
	}
	if err = a.Store.BindTurnToProvider(ctx, turn, turn, a.now); err != nil {
		return err
	}
	if a.beforeAcceptance != nil {
		a.beforeAcceptance()
		return ctx.Err()
	}
	request, _ := domain.CoordinationWorkID(key)
	if !strings.Contains(prompt, "ao workflows submit --file - --assignment "+request) {
		return errors.New("missing assignment selector")
	}
	if a.pauseAfterDelivery {
		return nil
	}
	system, raw, _ := strings.Cut(prompt, "\nAssignment data (JSON):\n")
	var data assignment
	if err = json.Unmarshal([]byte(raw), &data); err != nil {
		return err
	}
	fn, ok := responses.Load(a.T)
	if !ok {
		return errors.New("missing test agent")
	}
	scoped := a.agentScope(ctx, id)
	if a.onAssignment != nil {
		a.onAssignment(scoped, id, request, data)
	}
	result := fn.(func(string, assignment) string)(system, data)
	_, err = a.AgentIO(scoped, id, request, &result)
	if err != nil && a.correctSubmission != nil {
		result = a.correctSubmission(system, data)
		_, err = a.AgentIO(scoped, id, request, &result)
	}
	if err == nil {
		if _, err = a.AgentIO(scoped, id, request, &result); err != nil {
			return err
		}
	}
	return a.Store.SettleTurn(ctx, conv.ID, turn, domain.TurnStateCompleted, "", a.now)
}

func TestWorkflowAgentTurnRecovery(t *testing.T) {
	for _, scenario := range []string{"submitted", "cancelled", "no result"} {
		t.Run(scenario, func(t *testing.T) {
			h, a, c := claimedReader(t)
			agents := h.Agents.(*controlledAgents)
			agents.pauseAfterDelivery = true
			out := a.Execute(h.ctx, c)
			if !out.Unknown {
				t.Fatalf("expected pending turn, got %+v", out)
			}
			// Lose the launch acknowledgement before the workflow records anything.
			h.restart()
			h.now = h.now.Add(lease * 2)
			a.Coordinator = h.Coordinator
			cmd := h.view().Commands[0]
			w, found, err := h.Store.GetCoordinationWork(h.ctx, cmd.AgentRequest)
			must(t, err)
			if !found || w.Phase != "running" || w.WakeState != "unavailable" || w.TargetTurnID == "" {
				t.Fatalf("missing assigned turn %+v", w)
			}
			if _, ok, err := h.claimOne(); err != nil || ok {
				t.Fatal("reclaimed paid turn", err)
			}
			child := w.TargetSessionID
			scoped := h.agentScope(h.ctx, child)
			payload := `{"content":"approved bytes"}`
			for _, ctx := range []context.Context{h.ctx, caller.With(h.ctx, string(child)), caller.WithAgentScope(h.ctx, string(h.id.Root), "project"), caller.WithAgentScope(h.ctx, string(child), "other"), caller.WithAgentIdentity(h.ctx, string(child), "project", "replaced")} {
				if _, err := h.AgentIO(ctx, child, w.ID, &payload); err == nil {
					t.Fatal("wrong caller accepted")
				}
			}
			bad := `{"content":" "}`
			if _, err = h.AgentIO(scoped, child, w.ID, &bad); err == nil || !strings.Contains(err.Error(), "nonblank") {
				t.Fatal(err)
			}
			key := domain.CoordinationWorkDeliveryID(w.ID)
			cost := 0.25
			for range 2 {
				must(t, h.Store.RecordConversationUsageSample(h.ctx, domain.ConversationUsageSample{ID: "event", ConversationID: key, Owner: domain.SessionConversationOwner(child), Harness: domain.HarnessDeepSeek, ControllerGeneration: key, SampledAt: h.now, CostReported: true, Usage: domain.ConversationUsage{Cost: &cost, Currency: "USD"}}))
			}
			if scenario == "cancelled" {
				must(t, h.Observe(h.ctx, h.id, h.view().Version, Observation{Source: "cancel", Stop: "cancelled"}))
				if _, err = h.AgentIO(scoped, child, w.ID, &payload); err == nil {
					t.Fatal("late result accepted")
				}
				return
			}
			if scenario == "submitted" {
				_, err = h.AgentIO(scoped, child, w.ID, &payload)
				must(t, err)
				h.restart()
				a.Coordinator = h.Coordinator
				_, err = h.AgentIO(scoped, child, w.ID, &payload)
				must(t, err)
				if _, err = h.AgentIO(scoped, child, w.ID, &bad); err == nil {
					t.Fatal("conflicting result accepted")
				}
			}
			must(t, h.Store.SettleTurn(h.ctx, key, w.TargetTurnID, domain.TurnStateCompleted, "", h.now))
			svc := coordination.New(coordination.Deps{Store: h.Store})
			for range 2 {
				must(t, svc.RunOnce(h.ctx))
			}
			if _, err = h.AgentIO(scoped, child, w.ID, &bad); err == nil {
				t.Fatal("accepted after completed turn")
			}
			host := Host{Coordinator: h.Coordinator}
			_, err = host.inspectReceipt(h.ctx, a, h.view())
			must(t, err)
			next := h.view().Commands
			if scenario == "submitted" && (len(next) != 1 || next[0].Status != "gate") || scenario == "no result" && len(next) != 0 {
				t.Fatalf("unexpected successor %+v", next)
			}
			limit, err := h.Store.TaskCostLimit(h.ctx, h.id.Root)
			must(t, err)
			if limit.ReportedCostUSD != cost {
				t.Fatalf("unexpected spend %v", limit.ReportedCostUSD)
			}
		})
	}
}

func TestWorkflowAgentBeforeReservation(t *testing.T) {
	h, a, c := claimedReader(t)
	h.restart()
	h.now = h.now.Add(2 * lease)
	host := liveHost(h, &observedSessions{}, &feedbackSink{}, &nativeLauncher{})
	owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
	must(t, err)
	a, err = host.receiver(h.ctx, owner)
	must(t, err)
	_, err = host.inspectReceipt(h.ctx, a, h.view())
	must(t, err)
	next := h.claim(c.Effect.Name)
	if next.Generation <= c.Generation || next.Effect.Key != c.Effect.Key {
		t.Fatal("lost original effect", next)
	}
	if out := a.Execute(h.ctx, c); !out.Unknown && out.Failure == "" {
		t.Fatal("expired generation delivered")
	}
	h.Agents.(*controlledAgents).pauseAfterDelivery = true
	if out := a.Execute(h.ctx, next); !out.Unknown {
		t.Fatal(out)
	}
	cmd := h.view().Commands[0]
	w, ok, err := h.Store.GetCoordinationWork(h.ctx, cmd.AgentRequest)
	must(t, err)
	if !ok || w.TargetTurnID == "" {
		t.Fatal("missing resumed turn")
	}
}

func queuedResearch(t *testing.T) (*harness, domain.WorkQueueItem) {
	h := fixture(t, implementation, false)
	must(t, h.Store.EnsureWorkQueue(h.ctx, "project", "lane", h.now))
	q, _, err := h.Store.GetWorkQueue(h.ctx, "project")
	must(t, err)
	_, err = h.Store.SetWorkQueueRunning(h.ctx, "project", q.Revision, true, "ready", h.now)
	must(t, err)
	const ref = "team.research@1"
	for _, d := range flow.ExampleDefinitions() {
		if d.Ref == ref {
			_, err = h.Store.EditWorkflow(h.ctx, "project", "publish", "", d)
			must(t, err)
		}
	}
	item, err := h.Store.CreateWorkQueueItem(h.ctx, domain.WorkQueueItem{
		ProjectID: "project", ID: "item", LaneID: "lane", CreationHash: "hash", Prompt: "research", CreatedAt: h.now,
		Attachments: []domain.WorkQueueAttachment{{Path: "attachment-1.md", Bytes: 8}},
		Settings: domain.WorkQueueSettings{TaskType: domain.TaskPlanning, WorkflowRef: ref,
			Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeAuto}},
			Mode: domain.SessionModeChat, TaskAgents: []domain.AgentPreset{}},
	})
	must(t, err)
	return h, item
}

func TestWorkflowQueueLostInput(t *testing.T) {
	h, item := queuedResearch(t)
	dependent, err := h.Store.CreateWorkQueueItem(h.ctx, domain.WorkQueueItem{
		ProjectID: item.ProjectID, ID: "dependent", LaneID: item.LaneID, CreationHash: "dependent", Prompt: "follow up", CreatedAt: h.now,
		DependencyIDs: []string{item.ID}, Settings: item.Settings, Attachments: item.Attachments,
	})
	must(t, err)
	db, err := sql.Open("sqlite", filepath.Join(h.dir, "ao.db"))
	must(t, err)
	defer db.Close()
	_, err = db.Exec("UPDATE work_queue_items SET attachments_json='[]' WHERE id=?", item.ID)
	must(t, err)
	for range 2 {
		_, ok, err := h.Store.ClaimWorkQueueItem(h.ctx, "project", "attempt", "dispatch", h.now)
		must(t, err)
		require.False(t, ok)
		got, _, err := h.Store.GetWorkQueueItem(h.ctx, item.ID)
		must(t, err)
		require.Empty(t, got.LeadSessionID)
		require.Equal(t, item.State, got.State)
		require.Equal(t, item.Revision+1, got.Revision)
		require.Equal(t, item.Settings, got.Settings)
		require.Contains(t, got.Error, "Add 1 more file")
		waiting, found, err := h.Store.GetWorkQueueItem(h.ctx, dependent.ID)
		must(t, err)
		require.True(t, found)
		require.Equal(t, "pending", waiting.State)
		require.Empty(t, waiting.LeadSessionID)
		require.Len(t, waiting.Dependencies, 1)
		require.Empty(t, waiting.Dependencies[0].Outcome)
	}
}

func TestWorkflowAgentQueueSettings(t *testing.T) {
	h, item := queuedResearch(t)
	h.Store.SetWorkflowAgentResolver(func(context.Context, domain.ProjectID, flow.Role) (flow.TaskAgentSettings, error) {
		return flow.TaskAgentSettings{AccountID: "replacement"}, nil
	})
	_, ok, err := h.Store.ClaimWorkQueueItem(h.ctx, "project", "attempt", "dispatch", h.now)
	must(t, err)
	got, _, err := h.Store.GetWorkQueueItem(h.ctx, "item")
	must(t, err)
	if ok || got.State != "pending" || !strings.Contains(got.Error, "restore the approved") || got.Settings.WorkflowSnapshot != item.Settings.WorkflowSnapshot {
		t.Fatalf("selection changed or admitted %+v", got)
	}
}

func TestWorkflowAgentBeforeReservationStopped(t *testing.T) {
	h, a, c := claimedReader(t)
	must(t, h.Observe(h.ctx, h.id, h.view().Version, Observation{Source: "cancel", Stop: "cancelled"}))
	h.restart()
	h.now = h.now.Add(2 * lease)
	a.Coordinator = h.Coordinator
	must(t, h.Reconcile(h.ctx, h.id, c.Effect.Key, a))
	if cmds := h.view().Commands; len(cmds) != 0 {
		t.Fatal("unreserved command still blocking recovery", cmds[0].Status)
	}
}

func TestWorkflowAgentClosureAfterReservation(t *testing.T) {
	for _, phase := range []string{"pending", "running"} {
		t.Run(phase, func(t *testing.T) {
			h := fixture(t, implementation, false)
			host, pr := publishedHandlerReader(h)
			owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
			must(t, err)
			a, err := host.receiver(h.ctx, owner)
			must(t, err)
			claims, err := a.Claims(h.ctx, h.view().State, "open")
			must(t, err)
			h.observe(claims)
			c := h.claim("specification-writer")
			agents := h.Agents.(*controlledAgents)
			ctx, cancel := context.WithCancel(h.ctx)
			defer cancel()
			if phase == "running" {
				agents.beforeAcceptance = cancel
			} else {
				agents.pauseBeforeSpawn = true
			}
			if out := a.launchAgent(ctx, c, ""); !out.Unknown {
				t.Fatal(out)
			}
			id := h.view().Commands[0].AgentRequest
			work := func() domain.CoordinationWork {
				w, found, err := h.Store.GetCoordinationWork(h.ctx, id)
				must(t, err)
				if !found {
					t.Fatal("missing request")
				}
				return w
			}
			if got := work(); got.Phase != phase {
				t.Fatal(got.Phase, got.Outcome)
			}
			pr.Closed = true
			must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
			h.restart()
			h.now = h.now.Add(2 * lease)
			svc := coordination.New(coordination.Deps{Store: h.Store, AdmitWorkflowAgent: h.AdmitAgent})
			must(t, svc.Process(h.ctx, id))
			w := work()
			if phase == "running" {
				if w.Phase != "running" || w.TargetTurnID == "" {
					t.Fatal("missed accepted turn", w.Phase)
				}
				must(t, h.Store.SettleTurn(h.ctx, domain.CoordinationWorkDeliveryID(id), w.TargetTurnID, domain.TurnStateCompleted, "", h.now))
				must(t, svc.Process(h.ctx, id))
				if work().Outcome != "completed" {
					t.Fatal(work().Outcome)
				}
			} else if w.Phase != "finished" || w.Outcome != "cancelled" || w.TargetSessionID != "" {
				t.Fatal(w.Phase, w.Outcome)
			}
			rec, _, err := h.Store.GetSession(h.ctx, h.id.Root)
			must(t, err)
			host = liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &feedbackSink{}, &nativeLauncher{})
			for range 3 {
				advanceLive(h, host)
			}
			if len(h.view().Commands) > 0 {
				t.Fatal("stale work still pending", h.view().Commands[0].Status)
			}
		})
	}
}

func TestWorkflowAgentHeldReservation(t *testing.T) {
	for _, scenario := range []string{"hold", "pause", "interrupted", "accepted-before-pause"} {
		t.Run(scenario, func(t *testing.T) {
			h, a, c := claimedReader(t)
			agents := h.Agents.(*controlledAgents)
			ctx, cancel := context.WithCancel(h.ctx)
			defer cancel()
			deliveries := 0
			agents.onDelivery = func() { deliveries++ }
			accepted := scenario == "accepted-before-pause"
			if accepted {
				agents.beforeAcceptance = cancel
			} else {
				agents.pauseBeforeSpawn = true
			}
			out := a.launchAgent(ctx, c, "")
			require.True(t, out.Unknown, out.Failure)
			id := h.view().Commands[0].AgentRequest
			work := func() domain.CoordinationWork {
				w, found, err := h.Store.GetCoordinationWork(h.ctx, id)
				must(t, err)
				require.True(t, found)
				return w
			}
			before := work()
			root := h.id.Root
			service := func() *coordination.Service {
				agents := h.Agents.(*controlledAgents)
				agents.pauseAfterDelivery = true
				return coordination.New(coordination.Deps{Store: h.Store, Spawner: agents, Messenger: agents, AdmitWorkflowAgent: h.AdmitAgent,
					PauseBoundary: func(_ context.Context, _ domain.SessionID, fn func() error) error { return fn() }})
			}
			leadTurn := func(turn string) {
				_, err := h.Store.AppendUserMessage(h.ctx, "lead-chat", root, "gen", domain.ConversationMessage{ID: "msg-" + turn, ClientMessageID: turn, Origin: domain.MessageOriginHuman, Text: "Continue"}, turn, h.now)
				must(t, err)
				must(t, h.Store.BindTurnToProvider(h.ctx, turn, turn, h.now))
			}
			var pause domain.CooperativePause
			if scenario == "hold" {
				h.observe(Observation{Source: "hold", Hold: "locked"})
			} else {
				_, err := h.Store.CreateConversation(h.ctx, "lead-chat", domain.ConversationScopeSession, "project", root, h.now)
				must(t, err)
				must(t, h.Store.ClaimChatControllerGeneration(h.ctx, root, "gen"))
				leadTurn("lead-turn")
				if scenario == "interrupted" {
					must(t, h.Store.SettleTurnByID(h.ctx, "lead-turn", domain.TurnStateInterrupted, "", h.now))
				} else {
					requester, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{ProjectID: "project", Kind: domain.KindWorker, Mode: domain.SessionModeChat, Harness: domain.HarnessCodex, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now})
					must(t, err)
					svc := service()
					pause, err = svc.RequestPause(h.ctx, coordination.PauseInput{ID: "checkpoint", CallerSessionID: requester.ID, TargetSessionID: root, Checkpoint: "before launch", Reason: "wait"})
					must(t, err)
					_, err = svc.ActOnPause(h.ctx, pause.ID, "ack", coordination.PauseAction{CallerSessionID: root})
					must(t, err)
					must(t, h.Store.SettleTurnByID(h.ctx, "lead-turn", domain.TurnStateCompleted, "", h.now))
				}
			}
			h.restart()
			h.now = h.now.Add(2 * lease)
			h.Agents.(*controlledAgents).onDelivery = agents.onDelivery
			svc := service()
			must(t, svc.Process(h.ctx, id))
			if accepted {
				require.Equal(t, 1, deliveries)
				require.Equal(t, "running", before.Phase)
				require.Equal(t, "running", work().Phase)
				require.Equal(t, before.TargetSessionID, work().TargetSessionID)
				require.Equal(t, "turn-"+domain.CoordinationWorkDeliveryID(id), work().TargetTurnID)
				return
			}
			require.Zero(t, deliveries)
			require.Equal(t, "pending", work().Phase)
			require.Empty(t, work().TargetSessionID)
			switch scenario {
			case "hold":
				h.observe(Observation{Source: "resume"})
			case "interrupted":
				leadTurn("resumed")
				must(t, h.Store.SettleTurnByID(h.ctx, "resumed", domain.TurnStateCompleted, "", h.now))
			case "pause":
				_, err := svc.ActOnPause(h.ctx, pause.ID, "cancel", coordination.PauseAction{CallerSessionID: pause.CallerSessionID})
				must(t, err)
				must(t, svc.Process(h.ctx, id))
				require.Equal(t, "pending", work().Phase)
				must(t, h.Store.PublishCooperativePause(h.ctx, pause.ID, "cancelled"))
			}
			must(t, svc.Process(h.ctx, id))
			sent := work()
			require.Equal(t, "running", sent.Phase)
			require.NotEmpty(t, sent.TargetTurnID)
			must(t, svc.Process(h.ctx, id))
			require.Equal(t, 1, deliveries)
			require.Equal(t, sent.TargetSessionID, work().TargetSessionID)
			require.Equal(t, sent.TargetTurnID, work().TargetTurnID)
		})
	}
}

func TestWorkflowAgentOversizedPrompt(t *testing.T) {
	h := fixture(t, implementation, false)
	const ref = "team.long@1"
	for _, d := range flow.ExampleDefinitions() {
		if d.Ref != "team.specification@1" {
			continue
		}
		src := strings.Replace(d.Source, d.Ref, ref, 1)
		src = strings.Replace(src, "Write a scoped specification", strings.Repeat("x", 105<<10), 1)
		_, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", flow.Definition{Ref: ref, Source: src})
		must(t, err)
	}
	host := livePlanning(h, ref)
	advanceLive(h, host)
	v := h.view()
	if len(v.Commands) != 0 || len(v.State.Failures) != 1 {
		t.Fatalf("pending=%d failures=%v", len(v.Commands), v.State.Failures)
	}
	for _, failure := range v.State.Failures {
		if !strings.Contains(failure, "shorten") {
			t.Fatal(failure)
		}
	}
	h.restart()
	if _, ok, err := h.claimOne(); err != nil || ok {
		t.Fatalf("claimed after restart: %v, %v", ok, err)
	}
}

func TestWorkflowAgentClosureBeforeReservation(t *testing.T) {
	h := fixture(t, implementation, false)
	host, pr := publishedHandlerReader(h)
	owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
	must(t, err)
	a, err := host.receiver(h.ctx, owner)
	must(t, err)
	observe := func(source string) {
		claims, err := a.Claims(h.ctx, h.view().State, source)
		must(t, err)
		h.observe(claims)
	}
	observe("open")
	c := h.claim("specification-writer")
	pr.Closed = true
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	observe("closed")
	v := h.view()
	require.True(t, v.State.OpenedBindings[c.Effect.Path].Draining)
	require.Equal(t, "claimed", v.Commands[0].Status)
	require.False(t, v.Commands[0].Superseded)
	h.restart()
	h.now = h.now.Add(2 * lease)
	a.Coordinator = h.Coordinator
	host.Coordinator = h.Coordinator
	inspected, err := host.inspectReceipt(h.ctx, a, h.view())
	must(t, err)
	require.True(t, inspected)
	v = h.view()
	require.Empty(t, v.Commands)
	require.Empty(t, v.State.Pending)
	require.True(t, v.State.RetiredReaders[c.Effect.Key])
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
}
