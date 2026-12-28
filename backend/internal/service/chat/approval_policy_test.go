package chat_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

func TestAndroidApprovalPolicy(t *testing.T) {
	ctx := t.Context()
	driver := newFakeConversation()
	h := newHarnessWithConversation(t, driver)
	desktop := domain.ConversationSettings{ApprovalMode: "auto", Model: "atlas", ReasoningEffort: "high", FastMode: true, PlanMode: true, AutoCompactWindow: "200k"}
	if _, err := h.svc.SetTurnSettings(ctx, testSession, desktop); err != nil {
		t.Fatal(err)
	}
	read := func() chat.ApprovalPolicy {
		view, err := h.svc.ApprovalPolicy(ctx, testSession, nil)
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	send := func(text string) domain.ConversationTurn {
		turn, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: text, Origin: domain.MessageOriginHuman})
		if err != nil {
			t.Fatal(err)
		}
		return turn
	}
	first, queued := send("active"), send("queued")
	view := read()
	if view.Mode != "auto" || len(view.Modes) != 4 || len(view.Options) != 0 {
		t.Fatalf("policy %+v", view)
	}
	change := chat.ApprovalChange{Revision: view.Revision, Value: "accept-edits"}
	desktop.Model = "river"
	if _, err := h.svc.SetTurnSettings(ctx, testSession, desktop); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.ApprovalPolicy(ctx, testSession, &change); !errors.Is(err, chat.ErrApprovalChanged) || h.ctrl.Settings() != desktop {
		t.Fatalf("lost concurrent model change %+v %v", h.ctrl.Settings(), err)
	}
	change.Revision = read().Revision
	if _, err := h.svc.ApprovalPolicy(ctx, testSession, &change); err != nil {
		t.Fatal(err)
	}
	desktop.ApprovalMode = "accept-edits"
	if len(driver.sentMessages()) != 1 || driver.sentMessages()[0].Settings.Approval != "auto" || read().Settings != desktop {
		t.Fatal("changed running turn or unrelated preferences")
	}
	snap, err := h.st.LoadConversationSnapshot(ctx, view.ConversationID)
	// Fast and Plan are live-only. Verify them on the actual dispatch below.
	desktop.FastMode, desktop.PlanMode = false, false
	if err != nil || snap.Conversation.Settings != desktop {
		t.Fatalf("stored %+v %v", snap.Conversation.Settings, err)
	}
	driver.emit(ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: first.ProviderTurnID, TurnState: domain.TurnStateCompleted})
	h.awaitTurnDispatch(t, queued.ID)
	sent := driver.sentMessages()
	if len(sent) != 2 || sent[1].Text != "queued" || sent[1].Settings != (ports.ChatTurnSettings{Model: "river", Effort: "high", Fast: true, Plan: true, Approval: "accept-edits"}) {
		t.Fatalf("wrong queued dispatch %+v", sent)
	}
}

type policyDriver struct {
	*fakeConversation
	options             []ports.ChatConfigOption
	changes             []string
	missingConfirmation bool
	rejectRestore       bool
	mismatchRestore     bool
	loseAck             bool
	actualMode          string
	compactions         int
}

func (d *policyDriver) Compact(context.Context) (ports.ChatCompactionResult, error) {
	d.compactions++
	return ports.ChatCompactionResult{}, nil
}

func (d *policyDriver) ListConfigOptions(context.Context) ([]ports.ChatConfigOption, error) {
	return d.options, nil
}
func (d *policyDriver) SetConfigOption(ctx context.Context, id string, value ports.ChatConfigOptionValue) ([]ports.ChatConfigOption, error) {
	d.changes = append(d.changes, id+"="+value.Select)
	if d.mismatchRestore && value.Select == "default" {
		return d.ListConfigOptions(ctx)
	}
	if d.rejectRestore && value.Select == "default" {
		return nil, errors.New("refused restore")
	}
	if id == "model" {
		d.options[0].Current = value
		return d.ListConfigOptions(ctx)
	}
	d.actualMode = value.Select
	d.options[1].Current = value
	if d.missingConfirmation && value.Select == "bypassPermissions" {
		return d.options[:1], nil
	}
	if d.loseAck && value.Select == "bypassPermissions" {
		return nil, context.Canceled
	}
	return d.ListConfigOptions(ctx)
}

func TestAndroidProviderApproval(t *testing.T) {
	ctx := t.Context()
	driver := &policyDriver{fakeConversation: newFakeConversation(), options: []ports.ChatConfigOption{
		{ID: "model", Type: "select", Current: ports.ChatConfigOptionValue{Select: "other"}, Choices: []ports.ChatConfigOptionChoice{{Value: "auto", PermissionMode: "auto"}}},
	}}
	caps := productionCaps()
	caps[ports.ChatCapabilityConfigOptions] = true
	driver.setCapabilities(caps)
	h := newHarnessWithConversationAndStoreForHarness(t, driver, func(st *sqlite.Store) chat.Store { return st }, domain.HarnessClaudeCode)
	want := domain.ConversationSettings{ApprovalMode: "auto", Model: "haiku", ReasoningEffort: "high", FastMode: true, PlanMode: true, AutoCompactWindow: "1m"}
	if _, err := h.svc.SetTurnSettings(ctx, testSession, want); err != nil {
		t.Fatal(err)
	}
	view, err := h.svc.ApprovalPolicy(ctx, testSession, nil)
	if err != nil || len(view.Options) != 0 || len(view.Modes) != 3 {
		t.Fatalf("model replaced approvals %+v %v", view, err)
	}
	option := ports.ChatConfigOption{ID: "mode", Type: "select", Current: ports.ChatConfigOptionValue{Select: "build"},
		Choices: []ports.ChatConfigOptionChoice{{Value: "plan"}, {Value: "build"}}}
	driver.options = append(driver.options, option)
	view, err = h.svc.ApprovalPolicy(ctx, testSession, nil)
	if err != nil || len(view.Options) != 0 {
		t.Fatalf("execution mode %+v %v", view, err)
	}
	if view.Project != nil {
		t.Fatal("native Plan exposed project settings")
	}
	want.PlanMode = false
	if _, err := h.svc.SetTurnSettings(ctx, testSession, want); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"plan", "Plan Mode", "unmapped", "build"} {
		driver.options[1].Current.Select = mode
		view, err = h.svc.ApprovalPolicy(ctx, testSession, nil)
		if err != nil || (view.Project != nil) != (mode == "build") {
			t.Fatalf("execution mode %q: %+v %v", mode, view, err)
		}
	}
	driver.options[1].Choices = append(option.Choices, ports.ChatConfigOptionChoice{Value: "default"}, ports.ChatConfigOptionChoice{Value: "acceptEdits"})
	driver.options[1].Current.Select = "default"
	caps[ports.ChatCapabilityApprovals] = false
	driver.setCapabilities(caps)
	view, err = h.svc.ApprovalPolicy(ctx, testSession, nil)
	if err != nil || view.Mode != "" || len(view.Modes) != 0 {
		t.Fatalf("missing approval capability exposed a native grant %+v %v", view, err)
	}
	caps[ports.ChatCapabilityApprovals] = true
	driver.setCapabilities(caps)
	view, err = h.svc.ApprovalPolicy(ctx, testSession, nil)
	if err != nil || view.ConfirmationRequired || view.Mode != "default" || len(view.Options) != 1 || len(view.Options[0].Choices) != 2 || !slices.Contains(view.Unavailable, "auto") {
		t.Fatalf("model restriction %+v %v", view, err)
	}
	if options, err := h.svc.ConfigOptions(ctx, testSession); err != nil || len(options) != 2 || options[1].Current.Select != "default" {
		t.Fatalf("Desktop ignored the model restriction: %+v %v", options, err)
	}
	for _, change := range []chat.ApprovalChange{
		{ConfigID: "model", Value: "auto"}, {ConfigID: "mode", Value: "plan"}, {ConfigID: "mode", Value: "auto"}, {Value: "accept-edits"},
	} {
		change.Revision = view.Revision
		if _, err := h.svc.ApprovalPolicy(ctx, testSession, &change); !errors.Is(err, ports.ErrChatConfigOptionInvalid) {
			t.Fatalf("accepted %+v %v", change, err)
		}
	}
	change := chat.ApprovalChange{Revision: view.Revision, ConfigID: "mode", Value: "acceptEdits"}
	if _, err := h.svc.ApprovalPolicy(ctx, testSession, &change); err != nil {
		t.Fatal(err)
	}
	want.ApprovalMode = "accept-edits"
	if !slices.Equal(driver.changes, []string{"mode=acceptEdits"}) || len(driver.sentMessages()) != 0 || h.ctrl.Settings() != want {
		t.Fatalf("unexpected provider state %+v %+v", driver.changes, h.ctrl.Settings())
	}
	driver.options[1].Current.Select = "plan"
	if options, err := h.svc.ConfigOptions(ctx, testSession); err != nil || len(options) != 2 || options[1].Current.Select != "plan" {
		t.Fatalf("Desktop replaced Plan with a permission: %+v %v", options, err)
	}
	driver.options[1].Current.Select = "acceptEdits"
	if _, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "next", Origin: domain.MessageOriginHuman}); err != nil {
		t.Fatal(err)
	}
	if driver.sentMessages()[0].Settings.Approval != "accept-edits" {
		t.Fatal("dispatch ignored provider choice")
	}
	view, err = h.svc.ApprovalPolicy(ctx, testSession, nil)
	if err != nil || !view.ProviderBusy {
		t.Fatalf("provider turn %+v %v", view, err)
	}
	if _, err := h.svc.ApprovalPolicy(ctx, testSession, &chat.ApprovalChange{Revision: view.Revision, ConfigID: "mode", Value: "default"}); !errors.Is(err, chat.ErrApprovalChanged) || len(driver.changes) != 1 {
		t.Fatal("changed in-flight provider mode")
	}
}

func TestAndroidApprovalRecipients(t *testing.T) {
	ctx := t.Context()
	st := openStore(t)
	path := t.TempDir()
	drivers := []*fakeConversation{newFakeConversation(), newFakeConversation(), newFakeConversation(), newFakeConversation()}
	seq := &sequenceDriver{}
	for _, d := range drivers {
		d.providerConversationID = uuid.NewString()
		seq.conversations = append(seq.conversations, d)
	}
	svc := chat.New(chat.Options{Store: st, Sessions: st, Reader: fullSnapshotReader(st), Log: slog.New(slog.DiscardHandler), NewID: uuid.NewString, Drivers: fakeRegistry{driver: seq}})
	defer svc.StopAll(ctx)
	start := func(project domain.ProjectID, kind domain.SessionKind, parent domain.SessionID) domain.SessionID {
		record, err := st.CreateSession(ctx, domain.SessionRecord{ProjectID: project, Kind: kind, TaskParentID: parent, Harness: domain.HarnessCodex,
			Mode: domain.SessionModeChat, CreatedAt: time.Now(), UpdatedAt: time.Now(), Metadata: domain.SessionMetadata{WorkspacePath: path}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Start(ctx, chat.StartConfig{SessionID: record.ID, Kind: kind, ProjectID: project, Harness: record.Harness, WorkspacePath: path, Permissions: "auto"}); err != nil {
			t.Fatal(err)
		}
		return record.ID
	}
	lead := start(testProject, domain.KindWorker, "")
	child := start(testProject, domain.KindTaskAgent, lead)
	project := start(testProject, domain.KindOrchestrator, "")
	standalone := start("", domain.KindWorker, "")
	for id, value := range map[domain.SessionID]string{child: "accept-edits", standalone: "default"} {
		view, err := svc.ApprovalPolicy(ctx, id, nil)
		if err != nil {
			t.Fatal(err)
		}
		change := chat.ApprovalChange{Revision: view.Revision, Value: value}
		if _, err := svc.ApprovalPolicy(ctx, lead, &change); !errors.Is(err, chat.ErrApprovalChanged) {
			t.Fatalf("cross-recipient %v", err)
		}
		if _, err := svc.ApprovalPolicy(ctx, id, &change); err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range []domain.SessionID{lead, child, project, standalone} {
		if len(drivers[i].sentMessages()) != 0 {
			t.Fatal("apply sent a message")
		}
		if _, err := svc.Send(ctx, id, ports.ChatUserMessage{Text: "next", Origin: domain.MessageOriginHuman}); err != nil {
			t.Fatal(err)
		}
		if got := drivers[i].sentMessages()[0].Settings.Approval; got != []domain.PermissionMode{"auto", "accept-edits", "auto", "default"}[i] {
			t.Fatalf("recipient %s: %s", id, got)
		}
	}
}

func TestAndroidApprovalReconnect(t *testing.T) {
	for _, agent := range []domain.AgentHarness{domain.HarnessOpenCodeV2, domain.HarnessDeepSeek} {
		t.Run(string(agent), func(t *testing.T) {
			ctx := t.Context()
			first := &terminatingConversation{fakeConversation: newFakeConversation()}
			h := newHarnessWithConversationAndStoreForHarness(t, first, func(st *sqlite.Store) chat.Store { return st }, agent)
			if _, err := h.svc.SetTurnSettings(ctx, testSession, domain.ConversationSettings{ApprovalMode: "default"}); err != nil {
				t.Fatal(err)
			}
			idle, err := h.svc.ApprovalPolicy(ctx, testSession, nil)
			if err != nil || idle.ProviderBusy {
				t.Fatal(idle, err)
			}
			turn, err := h.ctrl.Send(ctx, ports.ChatUserMessage{Text: "ask first"})
			if err != nil {
				t.Fatal(err)
			}
			first.emit(ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderTurnID: turn.ProviderTurnID, ProviderConversationID: first.ProviderConversationID()})
			request := ports.ChatEvent{
				Kind: ports.ChatEventApprovalRequested, ProviderTurnID: turn.ProviderTurnID, RequestID: "gate",
				ProviderItemID: "item", Summary: "Run command", ActivityKind: domain.ActivityKindCommand,
				ActivityStatus: domain.ActivityStatusPending, Decisions: []ports.ChatDecisionOption{{ID: "accept", Kind: ports.ChatDecisionAllowOnce}},
			}
			first.emit(request)
			pending := func(s store.ConversationSnapshot) bool {
				return len(s.Activities) == 1 && s.Activities[0].Status == domain.ActivityStatusPending
			}
			h.awaitSnapshot(t, pending)
			if _, err = h.svc.ApprovalPolicy(ctx, testSession, &chat.ApprovalChange{Revision: idle.Revision, Value: "auto"}); !errors.Is(err, chat.ErrApprovalChanged) {
				t.Errorf("accepted while pending: %v", err)
			}
			h.svc.StopAll(ctx)
			var resumed ports.ChatResumeConfig
			next := &liveReconnectedConversation{nativeHistoryConversation: &nativeHistoryConversation{fakeConversation: newFakeConversation()}}
			svc := chat.New(chat.Options{
				Store: h.st, Sessions: h.st, Reader: fullSnapshotReader(h.st),
				Drivers: fakeRegistry{driver: fakeDriver{conv: next, resumeCfg: &resumed}},
				Log:     slog.New(slog.DiscardHandler), NewID: uuid.NewString,
			})
			defer svc.StopAll(ctx)
			ctrl, err := svc.Start(ctx, chat.StartConfig{SessionID: testSession, ProjectID: testProject, Harness: agent, WorkspacePath: t.TempDir(), ProviderConversationID: first.ProviderConversationID(), Permissions: "auto"})
			if err != nil {
				t.Fatal(err)
			}
			if resumed.Permissions != "default" {
				t.Fatalf("replaying pending request under %q", resumed.Permissions)
			}
			next.emit(request)
			(&harness{st: h.st, ctrl: ctrl}).awaitSnapshot(t, pending)
			view, err := svc.ApprovalPolicy(ctx, testSession, nil)
			if err != nil || !view.ProviderBusy || view.Mode != "default" {
				t.Fatalf("reconnected %+v %v", view, err)
			}
		})
	}
}

func TestAndroidClaudeNativeReset(t *testing.T) {
	ctx := t.Context()
	d := &policyDriver{fakeConversation: newFakeConversation(), options: []ports.ChatConfigOption{{ID: "model", Type: "select"}}}
	caps := productionCaps()
	caps[ports.ChatCapabilityConfigOptions] = true
	d.setCapabilities(caps)
	h := newHarnessWithConversationAndStoreForHarness(t, d, func(st *sqlite.Store) chat.Store { return st }, domain.HarnessClaudeCode)
	if _, err := h.svc.SetTurnSettings(ctx, testSession, domain.ConversationSettings{ApprovalMode: "bypass-permissions"}); err != nil {
		t.Fatal(err)
	}
	view, err := h.svc.ApprovalPolicy(ctx, testSession, nil)
	if err != nil || slices.Contains(view.Modes, domain.PermissionModeDefault) {
		t.Errorf("offered unconfirmed reset: %+v %v", view, err)
	}
	if _, err := h.svc.ApprovalPolicy(ctx, testSession, &chat.ApprovalChange{Revision: view.Revision, Value: "default"}); !errors.Is(err, ports.ErrChatConfigOptionInvalid) {
		t.Fatalf("reset: %v", err)
	}
	if _, err := h.ctrl.Send(ctx, ports.ChatUserMessage{Text: "next"}); err != nil {
		t.Fatal(err)
	}
	if got := d.sentMessages()[0].Settings.Approval; got != "bypass-permissions" {
		t.Fatalf("dispatched %q", got)
	}
}

type reconnectedPolicyDriver struct{ *policyDriver }

func (*reconnectedPolicyDriver) ReconnectedLive() bool { return true }

type failedPolicyStore struct {
	chat.Store
	failed       bool
	rejectMarker bool
}

func (s *failedPolicyStore) SetConversationPermissionPending(ctx context.Context, id string, harness domain.AgentHarness, pending bool) error {
	if pending && s.rejectMarker {
		return errors.New("pending permission not saved")
	}
	return s.Store.SetConversationPermissionPending(ctx, id, harness, pending)
}

func (s *failedPolicyStore) SetConversationSettings(ctx context.Context, id string, next domain.ConversationSettings, now time.Time) error {
	if !s.failed && next.ApprovalMode == "bypass-permissions" {
		s.failed = true
		return errors.New("settings not saved")
	}
	return s.Store.SetConversationSettings(ctx, id, next, now)
}

func TestAndroidApprovalProviderFailure(t *testing.T) {
	for _, reason := range []string{"marker rejected", "persistence", "cancelled", "unconfirmed", "restore rejected", "restore mismatch"} {
		t.Run(reason, func(t *testing.T) {
			ctx := t.Context()
			d := &policyDriver{
				fakeConversation: newFakeConversation(), loseAck: reason == "cancelled",
				rejectRestore: reason == "restore rejected", mismatchRestore: reason == "restore mismatch",
				missingConfirmation: reason == "unconfirmed",
				options: []ports.ChatConfigOption{
					{ID: "model", Type: "select"},
					{ID: "mode", Type: "select", Current: ports.ChatConfigOptionValue{Select: "default"},
						Choices: []ports.ChatConfigOptionChoice{{Value: "default"}, {Value: "bypassPermissions"}}},
				},
			}
			caps := productionCaps()
			caps[ports.ChatCapabilityConfigOptions] = true
			caps[ports.ChatCapabilityCompaction] = true
			d.setCapabilities(caps)
			h := newHarnessWithConversationAndStoreForHarness(t, d, func(st *sqlite.Store) chat.Store {
				return &failedPolicyStore{Store: st, rejectMarker: reason == "marker rejected"}
			}, domain.HarnessClaudeCode)
			if _, err := h.svc.SetTurnSettings(ctx, testSession, domain.ConversationSettings{ApprovalMode: "default"}); err != nil {
				t.Fatal(err)
			}
			var first string
			if d.rejectRestore || d.mismatchRestore {
				h.conv = d.fakeConversation
				first = completeTurn(t, h, "original", "provider-turn-1")
				h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool { return len(s.Turns) == 1 && s.Turns[0].State.Terminal() })
			}
			priorSends := len(d.sentMessages())
			view, err := h.svc.ApprovalPolicy(ctx, testSession, nil)
			if err != nil {
				t.Fatal(err)
			}
			_, changeErr := h.svc.ApprovalPolicy(ctx, testSession, &chat.ApprovalChange{Revision: view.Revision, ConfigID: "mode", Value: "bypassPermissions"})
			blocked := d.rejectRestore || d.mismatchRestore
			if changeErr == nil || errors.Is(changeErr, chat.ErrApprovalUnconfirmed) != blocked || d.mismatchRestore && !errors.Is(changeErr, chat.ErrApprovalChanged) {
				t.Fatalf("unexpected change result: %v", changeErr)
			}
			if h.ctrl.Settings().ApprovalMode != "default" || len(d.sentMessages()) != priorSends {
				t.Fatal("unexpected policy or prompt")
			}
			if reason == "marker rejected" && len(d.changes) != 0 {
				t.Fatalf("changed provider before recording pending permission: %+v", d.changes)
			}
			pending, err := h.st.ConversationPermissionPending(ctx, view.ConversationID, domain.HarnessClaudeCode)
			if err != nil || pending != blocked {
				t.Fatalf("pending after failure: %v %v", pending, err)
			}
			_, err = h.ctrl.Send(ctx, ports.ChatUserMessage{Text: "next"})
			if blocked {
				if !errors.Is(err, chat.ErrApprovalUnconfirmed) || len(d.sentMessages()) != priorSends {
					t.Fatalf("dispatched with unconfirmed mode %v", err)
				}
				if _, err := h.ctrl.Compact(ctx); !errors.Is(err, chat.ErrApprovalUnconfirmed) || d.compactions != 0 {
					t.Errorf("compactions %d while blocked: %v", d.compactions, err)
				}
				if _, err := h.svc.ApprovalPolicy(ctx, testSession, nil); !errors.Is(err, chat.ErrApprovalUnconfirmed) {
					t.Errorf("missing recovery instruction on readback: %v", err)
				}
				before := len(d.changes)
				if _, err := h.svc.SetConfigOption(ctx, testSession, "model", ports.ChatConfigOptionValue{Select: "haiku"}); !errors.Is(err, chat.ErrApprovalUnconfirmed) || len(d.changes) != before {
					t.Errorf("model edit reached blocked provider: %v %v", d.changes, err)
				}
				h.svc.StopAll(ctx)
				snap, loadErr := h.st.LoadConversationSnapshot(ctx, view.ConversationID)
				if loadErr != nil || snap.Conversation.Settings.ApprovalMode != "default" {
					t.Errorf("model edit persisted grant: %+v %v", snap.Conversation.Settings, loadErr)
				}
				// A legacy ACP relay replays the original setup catalog, even
				// though the surviving agent accepted session/set_mode.
				cached := slices.Clone(d.options)
				if d.rejectRestore {
					cached[1].Current.Select = "default"
				}
				rejoined := &reconnectedPolicyDriver{&policyDriver{fakeConversation: newFakeConversation(), options: cached, actualMode: d.actualMode}}
				rejoined.turnSeq = 1 // The original prompt already owns provider-turn-1.
				rejoined.setCapabilities(caps)
				other := domain.ConversationBranch{ID: "other", ConversationID: view.ConversationID, SessionID: testSession,
					ProviderConversationID: "other-provider", ParentBranchID: view.ActiveBranchID, ReplacedTurnID: first}
				if err := h.st.CreateConversationBranch(ctx, other, time.Now()); err != nil {
					t.Fatal(err)
				}
				next := chat.New(chat.Options{
					Store: h.st, Sessions: h.st, Reader: fullSnapshotReader(h.st), Log: slog.New(slog.DiscardHandler),
					Drivers: fakeRegistry{driver: fakeDriver{conv: rejoined, start: func(ports.ChatStartConfig) (ports.ChatConversation, error) {
						t.Fatal("started a replacement while blocked")
						return nil, nil
					}, resume: func(cfg ports.ChatResumeConfig) (ports.ChatConversation, error) {
						if cfg.ProviderConversationID == other.ProviderConversationID {
							t.Fatal("resumed a branch while blocked")
						}
						return rejoined, nil
					}}}, NewID: uuid.NewString,
				})
				defer next.StopAll(ctx)
				ctrl, startErr := next.Start(ctx, chat.StartConfig{SessionID: testSession, ProjectID: testProject, Harness: domain.HarnessClaudeCode,
					WorkspacePath: t.TempDir(), ProviderConversationID: d.ProviderConversationID()})
				if startErr != nil {
					t.Fatal(startErr)
				}
				if ctrl.Settings().ApprovalMode != "default" || rejoined.actualMode != "bypassPermissions" {
					t.Errorf("reattached with saved %s, actual %s", ctrl.Settings().ApprovalMode, rejoined.actualMode)
				}
				if _, sendErr := ctrl.Send(ctx, ports.ChatUserMessage{Text: "reconnected"}); !errors.Is(sendErr, chat.ErrApprovalUnconfirmed) || len(rejoined.sentMessages()) != 0 {
					t.Fatalf("live reattach dispatched with bypass: %v", sendErr)
				}
				edit := ports.ChatUserMessage{Text: "edit", Origin: domain.MessageOriginHuman, ClientMessageID: "edit-blocked"}
				// Both the original request and a receipt replay are conclusive refusals.
				for range 2 {
					if _, err := next.EditMessage(ctx, testSession, first, edit); !errors.Is(err, chat.ErrApprovalUnconfirmed) || errors.Is(err, chat.ErrEditDeliveryUncertain) {
						t.Fatalf("blocked edit: %v", err)
					}
				}
				if _, err := next.ActivateBranch(ctx, testSession, other.ID); !errors.Is(err, chat.ErrApprovalUnconfirmed) {
					t.Fatalf("blocked activation: %v", err)
				}
				d = rejoined.policyDriver
				if _, err := next.SetConfigOption(ctx, testSession, "mode", ports.ChatConfigOptionValue{Select: "plan"}); !errors.Is(err, chat.ErrApprovalUnconfirmed) {
					t.Fatalf("accepted execution mode for recovery: %v", err)
				}
				if _, err = next.SetConfigOption(ctx, testSession, "mode", ports.ChatConfigOptionValue{Select: "default"}); err != nil {
					t.Fatal(err)
				}
				if d.actualMode != "default" || !slices.Equal(d.changes, []string{"mode=default"}) {
					t.Fatalf("recovery trusted stale catalog: %+v", d.changes)
				}
				if pending, err := h.st.ConversationPermissionPending(ctx, view.ConversationID, domain.HarnessClaudeCode); err != nil || pending {
					t.Fatalf("still pending after confirmation: %v %v", pending, err)
				}
				_, err = ctrl.Send(ctx, ports.ChatUserMessage{Text: "confirmed"})
			}
			if err != nil || d.options[1].Current.Select != "default" || d.sentMessages()[0].Settings.Approval != "default" {
				t.Fatalf("unsafe dispatch %+v %v", d.changes, err)
			}
		})
	}
}

func TestAndroidApprovalDesktopEdit(t *testing.T) {
	ctx := t.Context()
	driver := newFakeConversation()
	h := newHarnessWithConversation(t, driver)
	desktop, err := h.svc.SetTurnSettings(ctx, testSession, domain.ConversationSettings{Model: "river", ApprovalMode: "default"})
	if err != nil {
		t.Fatal(err)
	}
	view, err := h.svc.ApprovalPolicy(ctx, testSession, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.svc.ApprovalPolicy(ctx, testSession, &chat.ApprovalChange{Revision: view.Revision, Value: "accept-edits"}); err != nil {
		t.Fatal(err)
	}
	// The change event has not reached Desktop when the user picks Fast.
	desktop.FastMode = true
	got, err := h.svc.SetTurnSettingsPreservingApproval(ctx, testSession, desktop)
	if err != nil || got.ApprovalMode != "accept-edits" || !got.FastMode {
		t.Fatalf("stale Fast toggle %+v %v", got, err)
	}
	if _, err = h.ctrl.Send(ctx, ports.ChatUserMessage{Text: "next"}); err != nil {
		t.Fatal(err)
	}
	if sent := driver.sentMessages()[0].Settings; sent.Approval != "accept-edits" || !sent.Fast || sent.Model != "river" {
		t.Fatalf("stale dispatch %+v", sent)
	}
}

func TestAndroidApprovalHistory(t *testing.T) {
	ctx := t.Context()
	h, _, driver := newEditHarnessWithOptions(t, false,
		func(st *store.Store) chat.Store { return st },
		func(reader chat.SnapshotReader) chat.SnapshotReader { return reader }, nil, "bypass-permissions", false)
	first := completeTurn(t, h, "original", "provider-turn-1")
	h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool { return len(s.Turns) == 1 && s.Turns[0].State.Terminal() })
	if got := h.conv.sentMessages()[0].Settings.Approval; got != "bypass-permissions" {
		t.Fatalf("original policy: %q", got)
	}
	setPolicy := func(mode string) {
		t.Helper()
		view, err := h.svc.ApprovalPolicy(ctx, testSession, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.svc.ApprovalPolicy(ctx, testSession, &chat.ApprovalChange{Revision: view.Revision, Value: mode}); err != nil {
			t.Fatal(err)
		}
	}
	setPolicy("accept-edits")
	edit, err := h.svc.EditMessage(ctx, testSession, first, ports.ChatUserMessage{Text: "edited", ClientMessageID: "edit", Origin: domain.MessageOriginHuman})
	if err != nil {
		t.Fatal(err)
	}
	if launch, sent := driver.startConfigs[1], driver.fresh.sentMessages(); launch.Permissions != "accept-edits" || len(sent) != 1 || sent[0].Text != "edited" || sent[0].Settings.Approval != "accept-edits" {
		t.Errorf("edit launch %q, sent %+v", launch.Permissions, sent)
	}
	driver.fresh.emit(ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderTurnID: "provider-turn-101"},
		ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: "provider-turn-101", TurnState: domain.TurnStateCompleted})
	h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool { return len(s.Turns) == 1 && s.Turns[0].State.Terminal() })
	// Change again to distinguish the latest policy from the edited branch launch.
	setPolicy("auto")
	if _, err := h.svc.ActivateBranch(ctx, testSession, edit.SourceBranchID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "after activation", Origin: domain.MessageOriginHuman}); err != nil {
		t.Fatal(err)
	}
	if resume, sent := driver.resumeCalls[0], driver.resumed["thread-1"].sentMessages(); resume.Permissions != "auto" || len(sent) != 1 || sent[0].Text != "after activation" || sent[0].Settings.Approval != "auto" {
		t.Errorf("resume %q, sent %+v", resume.Permissions, sent)
	}
}

func TestAndroidApprovalStaleCatalog(t *testing.T) {
	ctx := t.Context()
	d := &policyDriver{fakeConversation: newFakeConversation(), options: []ports.ChatConfigOption{
		{ID: "model", Type: "select"},
		{ID: "mode", Type: "select", Current: ports.ChatConfigOptionValue{Select: "default"},
			Choices: []ports.ChatConfigOptionChoice{{Value: "default"}, {Value: "bypassPermissions"}}},
	}}
	caps := productionCaps()
	caps[ports.ChatCapabilityConfigOptions] = true
	d.setCapabilities(caps)
	h := newHarnessWithConversationAndStoreForHarness(t, d, func(st *sqlite.Store) chat.Store { return st }, domain.HarnessClaudeCode)
	if _, err := h.svc.SetTurnSettings(ctx, testSession, domain.ConversationSettings{ApprovalMode: "default"}); err != nil {
		t.Fatal(err)
	}
	setup := slices.Clone(d.options)
	view, err := h.svc.ApprovalPolicy(ctx, testSession, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.ApprovalPolicy(ctx, testSession, &chat.ApprovalChange{Revision: view.Revision, ConfigID: "mode", Value: "bypassPermissions"}); err != nil {
		t.Fatal(err)
	}
	h.svc.StopAll(ctx)
	rejoined := &reconnectedPolicyDriver{&policyDriver{fakeConversation: newFakeConversation(), options: setup, actualMode: d.actualMode}}
	rejoined.setCapabilities(caps)
	svc := chat.New(chat.Options{
		Store: h.st, Sessions: h.st, Reader: fullSnapshotReader(h.st), Log: slog.New(slog.DiscardHandler),
		Drivers: fakeRegistry{driver: fakeDriver{conv: rejoined}}, NewID: uuid.NewString,
	})
	defer svc.StopAll(ctx)
	ctrl, err := svc.Start(ctx, chat.StartConfig{SessionID: testSession, ProjectID: testProject, Harness: domain.HarnessClaudeCode,
		WorkspacePath: t.TempDir(), ProviderConversationID: d.ProviderConversationID()})
	if err != nil {
		t.Fatal(err)
	}
	checkCatalog := func(operation string, options []ports.ChatConfigOption, err error) {
		t.Helper()
		if err != nil || len(options) != 2 || options[1].ID != "mode" || options[1].Current.Select != "bypassPermissions" ||
			!slices.ContainsFunc(options[1].Choices, func(choice ports.ChatConfigOptionChoice) bool {
				return choice.Value == options[1].Current.Select && choice.PermissionMode == "bypass-permissions"
			}) {
			t.Errorf("%s shows the wrong permission: %+v %v", operation, options, err)
		}
	}
	options, err := svc.ConfigOptions(ctx, testSession)
	checkCatalog("reattach GET", options, err)
	options, err = svc.SetConfigOption(ctx, testSession, "model", ports.ChatConfigOptionValue{Select: "haiku"})
	checkCatalog("model PATCH", options, err)
	options, err = svc.ConfigOptions(ctx, testSession)
	checkCatalog("subsequent GET", options, err)
	if rejoined.options[1].Current.Select != "default" || !slices.Equal(rejoined.changes, []string{"model=haiku"}) {
		t.Fatalf("display changed provider state: %+v %v", rejoined.options, rejoined.changes)
	}
	snap, err := h.st.LoadConversationSnapshot(ctx, view.ConversationID)
	if err != nil || snap.Conversation.Settings.ApprovalMode != "bypass-permissions" || snap.Conversation.Settings.Model != "haiku" {
		t.Errorf("model edit overwrote policy: %+v %v", snap.Conversation.Settings, err)
	}
	if _, err := ctrl.Send(ctx, ports.ChatUserMessage{Text: "next"}); err != nil {
		t.Fatal(err)
	}
	if sent := rejoined.sentMessages()[0].Settings; sent.Approval != "bypass-permissions" || sent.Model != "haiku" || rejoined.actualMode != "bypassPermissions" {
		t.Fatalf("dispatch %+v, provider %s", sent, rejoined.actualMode)
	}
}

func TestAndroidLaunchModelPolicy(t *testing.T) {
	ctx := t.Context()
	st := openStore(t)
	driver := &policyDriver{fakeConversation: newFakeConversation(), options: []ports.ChatConfigOption{
		{ID: "mode", Type: "select", Current: ports.ChatConfigOptionValue{Select: "default"},
			Choices: []ports.ChatConfigOptionChoice{{Value: "default"}, {Value: "acceptEdits"}}},
	}}
	caps := productionCaps()
	caps[ports.ChatCapabilityConfigOptions] = true
	driver.setCapabilities(caps)
	svc := chat.New(chat.Options{Store: st, Sessions: st, Reader: fullSnapshotReader(st), Log: slog.New(slog.DiscardHandler),
		Drivers: fakeRegistry{driver: fakeDriver{conv: driver}}, NewID: uuid.NewString})
	defer svc.StopAll(ctx)
	_, err := svc.Start(ctx, chat.StartConfig{SessionID: testSession, ProjectID: testProject, Harness: domain.HarnessClaudeCode,
		WorkspacePath: t.TempDir(), Model: "haiku", Permissions: "auto", CheckLaunchApproval: true})
	if !errors.Is(err, ports.ErrChatPermissionModeUnsupported) || len(driver.sentMessages()) != 0 {
		t.Fatalf("unexpected model fallback: %v, %v", err, driver.sentMessages())
	}
}

func TestAndroidLaunchProviderSwitch(t *testing.T) {
	for _, guarded := range []bool{false, true} {
		h, _, driver := newEditHarnessWithOptions(t, false,
			func(st *store.Store) chat.Store { return st },
			func(reader chat.SnapshotReader) chat.SnapshotReader { return reader }, nil, "auto", guarded)
		if lastStart(driver).CheckLaunchApproval != guarded {
			t.Fatal("initial guard missing")
		}
		driver.target = func(conv *fakeConversation) ports.ChatConversation {
			caps := productionCaps()
			caps[ports.ChatCapabilityConfigOptions] = true
			conv.setCapabilities(caps)
			return &policyDriver{fakeConversation: conv, options: []ports.ChatConfigOption{
				{ID: "mode", Type: "select", Current: ports.ChatConfigOptionValue{Select: "default"},
					Choices: []ports.ChatConfigOptionChoice{{Value: "default"}, {Value: "acceptEdits"}}},
			}}
		}
		if err := h.svc.SwitchProvider(t.Context(), testSession, domain.ProviderSwitchRequest{
			TargetHarness: domain.HarnessClaudeCode, IdempotencyKey: "switch-model", Model: "haiku",
		}); err != nil || lastStart(driver).CheckLaunchApproval {
			t.Fatalf("switch after guarded=%t reused launch check or failed: %v", guarded, err)
		}
	}
}

type openingPolicyDriver struct {
	*policyDriver
	guarded bool
}

func (d *openingPolicyDriver) SendTurn(ctx context.Context, msg ports.ChatUserMessage) (ports.ChatTurnRef, error) {
	if msg.Settings.Approval == ports.PermissionModeAuto {
		if d.guarded {
			return ports.ChatTurnRef{}, ports.ErrChatPermissionModeUnsupported
		}
		msg.Settings.Approval = ports.PermissionModeDefault
	}
	return d.fakeConversation.SendTurn(ctx, msg)
}

func TestAndroidLaunchReconnect(t *testing.T) {
	for _, tc := range []struct {
		value string
		mode  domain.PermissionMode
	}{{"acceptEdits", "accept-edits"}, {"default", "default"}} {
		t.Run(tc.value, func(t *testing.T) { testLaunchReconnect(t, tc.value, tc.mode, false) })
	}
	t.Run("failed-provider-switch", func(t *testing.T) { testLaunchReconnect(t, "default", "default", true) })
}

func testLaunchReconnect(t *testing.T, value string, mode domain.PermissionMode, failSwitch bool) {
	ctx := t.Context()
	st := openStore(t)
	path := t.TempDir()
	rec, err := st.CreateSession(ctx, domain.SessionRecord{ProjectID: testProject, Kind: domain.KindWorker,
		Harness: domain.HarnessClaudeCode, Mode: domain.SessionModeChat, CreatedAt: time.Now(), UpdatedAt: time.Now(),
		CheckLaunchApproval: true, Metadata: domain.SessionMetadata{Permissions: "auto", WorkspacePath: path}})
	if err != nil {
		t.Fatal(err)
	}
	cfg := chat.StartConfig{SessionID: rec.ID, ProjectID: testProject, Kind: rec.Kind, Harness: rec.Harness, WorkspacePath: path, Permissions: "auto"}
	first := newFakeConversation()
	svc := chat.New(chat.Options{Store: st, Sessions: st, Reader: fullSnapshotReader(st), Log: slog.New(slog.DiscardHandler),
		NewID: uuid.NewString, Drivers: fakeRegistry{driver: fakeDriver{conv: first}}})
	if _, err := svc.Start(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	svc.StopAll(ctx)

	var resumed ports.ChatResumeConfig
	var driver *openingPolicyDriver
	backend := fakeDriver{
		start: func(ports.ChatStartConfig) (ports.ChatConversation, error) { return nil, errProviderSwitchTarget },
		resume: func(config ports.ChatResumeConfig) (ports.ChatConversation, error) {
			resumed = config
			provider := &policyDriver{fakeConversation: newFakeConversation(), options: []ports.ChatConfigOption{
				{ID: "model", Type: "select"},
				{ID: "mode", Type: "select", Current: ports.ChatConfigOptionValue{Select: "default"},
					Choices: []ports.ChatConfigOptionChoice{{Value: "default"}, {Value: "acceptEdits"}}},
			}}
			driver = &openingPolicyDriver{guarded: config.CheckLaunchApproval, policyDriver: provider}
			if mode == "default" {
				driver.options[1].Choices = driver.options[1].Choices[:1]
			}
			caps := productionCaps()
			caps[ports.ChatCapabilityConfigOptions] = true
			driver.setCapabilities(caps)
			return driver, nil
		},
	}
	svc = chat.New(chat.Options{Store: st, Sessions: st, Reader: fullSnapshotReader(st), Log: slog.New(slog.DiscardHandler),
		NewID: uuid.NewString, Drivers: fakeRegistry{driver: backend}})
	defer svc.StopAll(ctx)
	cfg.ProviderConversationID = first.ProviderConversationID()
	ctrl, err := svc.Start(ctx, cfg)
	if err != nil || !resumed.CheckLaunchApproval || resumed.Permissions != "auto" {
		t.Fatalf("reconnect lost the reviewed opening: guard=%v mode=%s err=%v", resumed.CheckLaunchApproval, resumed.Permissions, err)
	}
	if err := st.ClearLaunchApproval(ctx, rec.ID, "old-generation"); !errors.Is(err, domain.ErrSessionChanged) {
		t.Fatalf("stale dispatch cleared the opening check: %v", err)
	}
	send := func(text string) error {
		_, err := svc.Send(ctx, rec.ID, ports.ChatUserMessage{Text: text, Origin: domain.MessageOriginHuman})
		return err
	}
	for i := 0; i < 2; i++ {
		if err := send("opening"); !errors.Is(err, ports.ErrChatPermissionModeUnsupported) {
			t.Fatalf("refusal: %v", err)
		}
	}
	if failSwitch {
		// Publish the source identity as the session manager would before a switch.
		rec, found, err := st.GetSession(ctx, rec.ID)
		if err != nil || !found {
			t.Fatalf("load source: %v", err)
		}
		rec.Metadata.ControllerGeneration = ctrl.Generation()
		rec.Metadata.ProviderConversationID = ctrl.ProviderConversationID()
		if err := st.UpdateSession(ctx, rec); err != nil {
			t.Fatal(err)
		}
		source := driver
		err = svc.SwitchProvider(ctx, rec.ID, domain.ProviderSwitchRequest{TargetHarness: domain.HarnessCodex, IdempotencyKey: "fail-target"})
		if !errors.Is(err, errProviderSwitchTarget) || source == driver {
			t.Fatalf("expected target start failure and source rollback, got %v", err)
		}
		if restored, getErr := svc.Controller(rec.ID); getErr != nil || restored == ctrl || resumed.Permissions != "auto" {
			t.Fatalf("rollback failed: %v, %v, policy=%q", err, getErr, resumed.Permissions)
		}
		if err := send("retry after rollback"); !errors.Is(err, ports.ErrChatPermissionModeUnsupported) || len(driver.sentMessages()) != 0 {
			t.Fatalf("restored source allowed a fallback: guard=%v sent=%+v err=%v", resumed.CheckLaunchApproval, driver.sentMessages(), err)
		}
	}
	view, err := svc.ApprovalPolicy(ctx, rec.ID, nil)
	if err != nil || !view.ConfirmationRequired || view.Mode != "default" || view.Settings.ApprovalMode != "auto" {
		t.Fatalf("missing guarded mismatch: %+v %v", view, err)
	}
	before := view.Revision
	view, err = svc.ApprovalPolicy(ctx, rec.ID, &chat.ApprovalChange{Revision: view.Revision, ConfigID: "mode", Value: value})
	if err != nil || view.ConfirmationRequired || view.Revision == before || view.Settings.ApprovalMode != mode || !slices.Equal(driver.changes, []string{"mode=" + value}) || len(driver.sentMessages()) != 0 {
		t.Fatalf("replacement policy: %s, err=%v", view.Settings.ApprovalMode, err)
	}
	saved, err := st.ConversationForSession(ctx, rec.ID)
	if err != nil || saved.Settings.ApprovalMode != mode {
		t.Fatalf("replacement not durable before retry: %+v %v", saved.Settings, err)
	}
	if _, err := svc.ApprovalPolicy(ctx, rec.ID, &chat.ApprovalChange{Revision: view.Revision, ConfigID: "mode", Value: value}); !errors.Is(err, ports.ErrChatConfigOptionInvalid) {
		t.Fatalf("reconfirmed an already applied policy: %v", err)
	}
	if pending, err := st.LaunchApprovalPending(ctx, rec.ID, rec.Harness); err != nil || !pending {
		t.Fatalf("guard consumed before dispatch: %v", err)
	}
	if err := send("replacement"); err != nil {
		t.Fatal(err)
	}
	if sent := driver.sentMessages(); len(sent) != 1 || sent[0].Text != "replacement" || sent[0].Settings.Approval != mode {
		t.Fatalf("unexpected sends: %+v", sent)
	}
	if pending, err := st.LaunchApprovalPending(ctx, rec.ID, rec.Harness); err != nil || pending {
		t.Fatalf("guard survived successful dispatch: %v", err)
	}
}
