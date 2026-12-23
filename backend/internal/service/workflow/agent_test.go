package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// Interrupt after the host claimed a real published role. Tests choose how
// far the receiver got before losing the scheduler's acknowledgement.
func claimedReader(t *testing.T) (*harness, *Implementation, Claim) {
	t.Helper()
	h := fixture(t, implementation, false)
	host := livePlanning(h, "team.specification@1")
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
		settings[r.Role] = flow.TaskAgentSettings{}
	}
	return p.WithAgents(settings, "owner")
}

var responses sync.Map

func testReaders(t *testing.T, fn func(string, assignment) string) {
	responses.Store(t, fn)
	t.Cleanup(func() { responses.Delete(t) })
}

// Only the harness is controlled. Exercise the ordinary coordinator,
// conversation tables, caller scope, validation and turn-end observation.
type controlledAgents struct {
	pauseAfterDelivery bool
	*harness
	coordination.Messenger
}

func (a *controlledAgents) SubmitWorkflowAgent(ctx context.Context, in coordination.Input) (domain.CoordinationWork, error) {
	svc := coordination.New(coordination.Deps{Store: a.Store, Spawner: a, Messenger: a, AdmitWorkflowAgent: a.AdmitAgent})
	return svc.SubmitWorkflowAgent(ctx, in)
}
func (a *controlledAgents) Spawn(ctx context.Context, cfg ports.SpawnConfig) (domain.Session, int, int, error) {
	root, ok, err := a.Store.GetSession(ctx, cfg.TaskParentID)
	if err != nil || !ok || root.ID != cfg.ParentSessionID {
		return domain.Session{}, 0, 0, ErrStale
	}
	rec, _, err := a.Store.CreateClientRequestSession(ctx, domain.SessionRecord{ProjectID: root.ProjectID, TaskParentID: root.ID, Mode: cfg.RequestedMode, Kind: domain.KindTaskAgent, Harness: cfg.Harness, ClientRequestID: cfg.ClientRequestID, ClientRequestHash: cfg.ClientRequestHash, Metadata: domain.SessionMetadata{WorkspacePath: root.Metadata.WorkspacePath}, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: a.now}, CreatedAt: a.now, UpdatedAt: a.now})
	if err != nil {
		return domain.Session{}, 0, 0, err
	}
	return domain.Session{SessionRecord: rec}, 0, 0, a.Store.CommitClientRequestSession(ctx, rec.ID)
}
func (a *controlledAgents) Submit(ctx context.Context, id domain.SessionID, prompt, key string, _ domain.SessionID, _ *domain.MessageMetadata) error {
	if id == a.id.Root {
		return errors.New("unexpected lead wake")
	}
	conv, err := a.Store.CreateConversation(ctx, key, domain.ConversationScopeSession, "", id, a.now)
	if err != nil {
		return err
	}
	if err = a.Store.ClaimChatControllerGeneration(ctx, id, key); err != nil {
		return err
	}
	turn := "turn-" + key
	_, err = a.Store.AppendUserMessage(ctx, conv.ID, id, key, domain.ConversationMessage{ID: "msg-" + key, Origin: domain.MessageOriginAutomation, Text: prompt, ClientMessageID: key}, turn, a.now)
	if err != nil {
		return err
	}
	if err = a.Store.BindTurnToProvider(ctx, turn, turn, a.now); err != nil {
		return err
	}
	request, _ := domain.CoordinationWorkID(key)
	if err = a.Store.AcceptCoordinationChatTurn(ctx, request, turn, a.now); err != nil {
		return err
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
	result := fn.(func(string, assignment) string)(system, data)
	scoped := caller.WithAgentScope(ctx, string(id), "project")
	if _, err = a.AgentIO(scoped, id, &result); err == nil {
		if _, err = a.AgentIO(scoped, id, &result); err != nil {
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
			scoped := caller.WithAgentScope(h.ctx, string(child), "project")
			payload := `{"content":"approved bytes"}`
			for _, ctx := range []context.Context{h.ctx, caller.With(h.ctx, string(child)), caller.WithAgentScope(h.ctx, string(h.id.Root), "project"), caller.WithAgentScope(h.ctx, string(child), "other")} {
				if _, err := h.AgentIO(ctx, child, &payload); err == nil {
					t.Fatal("wrong caller accepted")
				}
			}
			bad := `{"content":" "}`
			if _, err = h.AgentIO(scoped, child, &bad); err == nil || !strings.Contains(err.Error(), "nonblank") {
				t.Fatal(err)
			}
			key := domain.CoordinationWorkDeliveryID(w.ID)
			cost := 0.25
			for range 2 {
				must(t, h.Store.RecordConversationUsageSample(h.ctx, domain.ConversationUsageSample{ID: "event", ConversationID: key, Owner: domain.SessionConversationOwner(child), Harness: domain.HarnessDeepSeek, ControllerGeneration: key, SampledAt: h.now, CostReported: true, Usage: domain.ConversationUsage{Cost: &cost, Currency: "USD"}}))
			}
			if scenario == "cancelled" {
				must(t, h.Observe(h.ctx, h.id, h.view().Version, Observation{Source: "cancel", Stop: "cancelled"}))
				if _, err = h.AgentIO(scoped, child, &payload); err == nil {
					t.Fatal("late result accepted")
				}
				return
			}
			if scenario == "submitted" {
				_, err = h.AgentIO(scoped, child, &payload)
				must(t, err)
				h.restart()
				a.Coordinator = h.Coordinator
				_, err = h.AgentIO(scoped, child, &payload)
				must(t, err)
				if _, err = h.AgentIO(scoped, child, &bad); err == nil {
					t.Fatal("conflicting result accepted")
				}
			}
			must(t, h.Store.SettleTurn(h.ctx, key, w.TargetTurnID, domain.TurnStateCompleted, "", h.now))
			svc := coordination.New(coordination.Deps{Store: h.Store})
			for range 2 {
				must(t, svc.RunOnce(h.ctx))
			}
			if _, err = h.AgentIO(scoped, child, &bad); err == nil {
				t.Fatal("accepted after completed turn")
			}
			host := Host{Coordinator: h.Coordinator}
			_, err = host.inspectReceipt(h.ctx, a, h.view())
			must(t, err)
			next := h.view().Commands
			if len(next) != 1 || scenario == "submitted" && next[0].Status != "gate" || scenario == "no result" && next[0].Status != "pending" {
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

func TestWorkflowAgentQueueSettings(t *testing.T) {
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
		Settings: domain.WorkQueueSettings{TaskType: domain.TaskPlanning, WorkflowRef: ref,
			Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeAuto}},
			Mode: domain.SessionModeChat, TaskAgents: []domain.AgentPreset{}},
	})
	must(t, err)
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
