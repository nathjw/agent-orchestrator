package chat_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

type modelConversation struct {
	*fakeConversation
	models []ports.ChatModel
}

func (c *modelConversation) ListModels(context.Context) ([]ports.ChatModel, error) {
	return c.models, nil
}

func TestAndroidModelEffort(t *testing.T) {
	ctx := t.Context()
	driver := &modelConversation{newFakeConversation(), []ports.ChatModel{
		{ID: "atlas", Default: true, DefaultEffort: "low", Efforts: []string{"low", "high"}},
		{ID: "river", Efforts: []string{"high", "deep"}},
		{ID: "plain"},
	}}
	driver.setCapabilities(ports.ChatCapabilities{ports.ChatCapabilityModels: true, ports.ChatCapabilityConfigOptions: true})
	h := newHarnessWithConversation(t, driver)
	read := func() chat.ModelEffort {
		view, err := h.svc.ModelEffort(ctx, testSession, nil)
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	send := func(text string) domain.ConversationTurn {
		turn, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: text, ClientMessageID: text, Origin: domain.MessageOriginHuman})
		if err != nil {
			t.Fatal(err)
		}
		return turn
	}
	first := send("running")
	second := send("queued")
	view := read()
	river, deep, plain, low := "river", "deep", "plain", "low"
	patch := chat.ModelEffortChange{Revision: view.Revision, Model: &river, ReasoningEffort: &deep}
	driver.emit(ports.ChatEvent{Kind: ports.ChatEventAccountChanged, Account: &ports.ChatAccount{PlanLabel: "changed"}})
	h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool { return s.Conversation.Account != nil })
	if _, err := h.svc.ModelEffort(ctx, testSession, &patch); !errors.Is(err, chat.ErrModelEffortChanged) {
		t.Fatalf("stale account: %v", err)
	}
	patch.Revision = read().Revision
	driver.models[1].DisplayName = "New catalog"
	if _, err := h.svc.ModelEffort(ctx, testSession, &patch); !errors.Is(err, chat.ErrModelEffortChanged) {
		t.Fatalf("stale catalog: %v", err)
	}
	patch.Revision = read().Revision
	desktop := domain.ConversationSettings{PlanMode: true, FastMode: true, ApprovalMode: domain.PermissionModeAuto, AutoCompactWindow: "200k"}
	if _, err := h.svc.SetTurnSettings(ctx, testSession, desktop); err != nil {
		t.Fatal(err)
	}
	changed, err := h.svc.ModelEffort(ctx, testSession, &patch)
	if err != nil {
		t.Fatal(err)
	}
	if len(driver.sentMessages()) != 1 || driver.sentMessages()[0].Settings.Model != "" {
		t.Fatal("changed running turn")
	}
	driver.emit(ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: first.ProviderTurnID, TurnState: domain.TurnStateCompleted})
	h.awaitTurnDispatch(t, second.ID)
	sent := driver.sentMessages()
	if len(sent) != 2 || sent[1].Text != "queued" || sent[1].Settings != (ports.ChatTurnSettings{Model: river, Effort: deep, Fast: true, Plan: true, Approval: desktop.ApprovalMode}) {
		t.Fatalf("next dispatch: %+v", sent)
	}
	if _, err := h.svc.ModelEffort(ctx, testSession, &chat.ModelEffortChange{Revision: changed.Revision, ReasoningEffort: &low}); !errors.Is(err, ports.ErrChatConfigOptionInvalid) {
		t.Fatalf("invalid effort: %v", err)
	}
	empty := ""
	if _, err := h.svc.ModelEffort(ctx, testSession, &chat.ModelEffortChange{Revision: changed.Revision, ReasoningEffort: &empty}); !errors.Is(err, ports.ErrChatConfigOptionInvalid) {
		t.Fatalf("accepted reset without default effort: %v", err)
	}
	if _, err := h.svc.ModelEffort(ctx, testSession, &chat.ModelEffortChange{Revision: changed.Revision, Model: &plain}); err != nil {
		t.Fatal(err)
	}
	desktop.Model = plain
	if h.ctrl.Settings() != desktop {
		t.Fatalf("no effort: %+v", h.ctrl.Settings())
	}
	patch.Revision = read().Revision
	desktop.Model = river
	if _, err := h.svc.SetTurnSettings(ctx, testSession, desktop); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.ModelEffort(ctx, testSession, &patch); !errors.Is(err, chat.ErrModelEffortChanged) {
		t.Fatalf("stale selection: %v", err)
	}
	reset, err := h.svc.ModelEffort(ctx, testSession, &chat.ModelEffortChange{Revision: read().Revision, Model: &empty, ReasoningEffort: &empty})
	desktop.Model = ""
	if err != nil || reset.Model != "" || reset.ReasoningEffort != "" || h.ctrl.Settings() != desktop {
		t.Fatalf("reset to advertised defaults: %+v / %v", h.ctrl.Settings(), err)
	}
}

type providerSelectors struct{ *claudeDefaultsConversation }

func (c providerSelectors) ListConfigOptions(ctx context.Context) ([]ports.ChatConfigOption, error) {
	options, err := c.claudeDefaultsConversation.ListConfigOptions(ctx)
	return append(options, ports.ChatConfigOption{ID: "mode", Category: "model", Type: ports.ChatConfigOptionSelect,
		Current: ports.ChatConfigOptionValue{Select: "auto"}, Choices: []ports.ChatConfigOptionChoice{{Value: "auto"}}}), err
}

func (c providerSelectors) SetConfigOption(ctx context.Context, id string, value ports.ChatConfigOptionValue) ([]ports.ChatConfigOption, error) {
	if _, err := c.claudeDefaultsConversation.SetConfigOption(ctx, id, value); err != nil {
		return nil, err
	}
	return c.ListConfigOptions(ctx)
}

func TestAndroidProviderModelEffort(t *testing.T) {
	driver := providerSelectors{&claudeDefaultsConversation{fakeConversation: newFakeConversation(), model: "default", effort: "high"}}
	driver.setCapabilities(ports.ChatCapabilities{ports.ChatCapabilityConfigOptions: true, ports.ChatCapabilityModels: true})
	h := newHarnessWithConversationAndStoreForHarness(t, driver, func(st *sqlite.Store) chat.Store { return st }, domain.HarnessClaudeCode)
	ctx := t.Context()
	view, err := h.svc.ModelEffort(ctx, testSession, nil)
	if err != nil || len(view.Options) != 2 || len(view.Models) != 0 {
		t.Fatalf("selectors: %+v / %v", view, err)
	}
	model, effort, denied := "opus-4.7", "low", "auto"
	for _, patch := range []chat.ModelEffortChange{{Model: &denied}, {ReasoningEffort: &denied}, {Model: &model, ReasoningEffort: &effort}} {
		patch.Revision = view.Revision
		if _, err := h.svc.ModelEffort(ctx, testSession, &patch); !errors.Is(err, ports.ErrChatConfigOptionInvalid) {
			t.Fatalf("unexpected selector: %v", err)
		}
	}
	if len(driver.calls) != 0 {
		t.Fatal("denied option reached provider")
	}
	view, err = h.svc.ModelEffort(ctx, testSession, &chat.ModelEffortChange{Revision: view.Revision, Model: &model})
	if err != nil || view.ReasoningEffort != "default" {
		t.Fatalf("provider did not rebuild choices: %+v / %v", view, err)
	}
	if _, err := h.svc.ModelEffort(ctx, testSession, &chat.ModelEffortChange{Revision: view.Revision, ReasoningEffort: &effort}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "next", Origin: domain.MessageOriginHuman}); err != nil {
		t.Fatal(err)
	}
	if msg := driver.sentMessages()[0]; msg.Settings.Model != model || msg.Settings.Effort != effort || len(driver.calls) != 2 || msg.Settings.Approval == domain.PermissionModeAuto {
		t.Fatalf("provider dispatch: %+v", msg.Settings)
	}
}

func TestAndroidTeamModelEffort(t *testing.T) {
	ctx := t.Context()
	st := openStore(t)
	path := t.TempDir()
	create := func(kind domain.SessionKind, parent domain.SessionID) domain.SessionRecord {
		record, err := st.CreateSession(ctx, domain.SessionRecord{
			ProjectID: testProject, Kind: kind, TaskParentID: parent, Harness: domain.HarnessCodex,
			Mode: domain.SessionModeChat, CreatedAt: time.Now(), UpdatedAt: time.Now(),
			Metadata: domain.SessionMetadata{WorkspacePath: path},
		})
		if err != nil {
			t.Fatal(err)
		}
		return record
	}
	lead := create(domain.KindWorker, "")
	child := create(domain.KindTaskAgent, lead.ID)
	models := []ports.ChatModel{{ID: "atlas", Efforts: []string{"high"}}, {ID: "plain"}}
	a, b := &modelConversation{newFakeConversation(), models}, &modelConversation{newFakeConversation(), models}
	b.providerConversationID = "thread-2"
	svc := chat.New(chat.Options{
		Store: st, Sessions: st, Reader: fullSnapshotReader(st), Log: slog.New(slog.DiscardHandler), NewID: uuid.NewString,
		Drivers: fakeRegistry{driver: &sequenceDriver{conversations: []ports.ChatConversation{a, b}}},
	})
	defer svc.StopAll(ctx)
	start := func(row domain.SessionRecord, driver *modelConversation) chat.ModelEffort {
		driver.setCapabilities(ports.ChatCapabilities{ports.ChatCapabilityModels: true})
		_, err := svc.Start(ctx, chat.StartConfig{SessionID: row.ID, Kind: row.Kind, ProjectID: testProject, Harness: row.Harness, WorkspacePath: path})
		if err != nil {
			t.Fatal(err)
		}
		view, err := svc.ModelEffort(ctx, row.ID, nil)
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	first, second := start(lead, a), start(child, b)
	atlas, high, plain := "atlas", "high", "plain"
	change := chat.ModelEffortChange{Revision: first.Revision, Model: &atlas, ReasoningEffort: &high}
	if _, err := svc.ModelEffort(ctx, child.ID, &change); !errors.Is(err, chat.ErrModelEffortChanged) {
		t.Fatalf("cross-recipient patch: %v", err)
	}
	if _, err := svc.ModelEffort(ctx, lead.ID, &change); err != nil {
		t.Fatal(err)
	}
	// Drop the child's acknowledgement. Only a read may recover it.
	if _, err := svc.ModelEffort(ctx, child.ID, &chat.ModelEffortChange{Revision: second.Revision, Model: &plain}); err != nil {
		t.Fatal(err)
	}
	recovered, err := svc.ModelEffort(ctx, child.ID, nil)
	if err != nil || recovered.Model != plain {
		t.Fatalf("read back: %+v, %v", recovered, err)
	}
	for _, id := range []domain.SessionID{child.ID, lead.ID} {
		if _, err := svc.Send(ctx, id, ports.ChatUserMessage{Text: "next", Origin: domain.MessageOriginHuman}); err != nil {
			t.Fatal(err)
		}
	}
	if a.sentMessages()[0].Settings.Model != atlas || a.sentMessages()[0].Settings.Effort != high ||
		b.sentMessages()[0].Settings.Model != plain || b.sentMessages()[0].Settings.Effort != "" {
		t.Fatal("wrong next-turn recipient or settings")
	}
	if err := st.SetTaskAgentState(ctx, child.ID, true, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ModelEffort(ctx, child.ID, &chat.ModelEffortChange{Revision: recovered.Revision, Model: &atlas}); !errors.Is(err, domain.ErrTaskAgentReadOnly) {
		t.Fatalf("locked child: %v", err)
	}
}

type omittedCatalog struct {
	providerSelectors
	early bool
}

func (c omittedCatalog) ListConfigOptions(ctx context.Context) ([]ports.ChatConfigOption, error) {
	options, err := c.providerSelectors.ListConfigOptions(ctx)
	if c.early && err == nil {
		options[1].EffortModel = c.model
	}
	return options, err
}

func (c omittedCatalog) SetConfigOption(_ context.Context, id string, value ports.ChatConfigOptionValue) ([]ports.ChatConfigOption, error) {
	c.calls = append(c.calls, id)
	if id == "model" {
		c.model = value.Select
		if c.early {
			c.effort = "medium"
		}
	} else {
		c.effort = value.Select
	}
	return nil, nil
}

func TestAndroidProviderSelection(t *testing.T) {
	for _, scenario := range []string{"missing catalog", "early catalog", "desktop model", "desktop effort", "same displayed effort", "ordinary completion"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			driver := providerSelectors{&claudeDefaultsConversation{fakeConversation: newFakeConversation(), model: "default", effort: "high"}}
			driver.setCapabilities(ports.ChatCapabilities{ports.ChatCapabilityConfigOptions: true})
			var conv ports.ChatConversation = driver
			if scenario == "missing catalog" || scenario == "early catalog" {
				conv = omittedCatalog{driver, scenario == "early catalog"}
			}
			h := newHarnessWithConversationAndStoreForHarness(t, conv, func(st *sqlite.Store) chat.Store { return st }, domain.HarnessClaudeCode)
			read := func() chat.ModelEffort {
				view, err := h.svc.ModelEffort(ctx, testSession, nil)
				if err != nil {
					t.Fatal(err)
				}
				return view
			}
			model, effort := "opus-4.7", "low"
			patch := func(view chat.ModelEffort) error {
				_, err := h.svc.ModelEffort(ctx, testSession, &chat.ModelEffortChange{Revision: view.Revision, ReasoningEffort: &effort})
				return err
			}
			switch scenario {
			case "early catalog":
				_, err := h.svc.ModelEffort(ctx, testSession, &chat.ModelEffortChange{Revision: read().Revision, Model: &model})
				if err != nil {
					t.Fatalf("authoritative update ignored: %v", err)
				}
				for range 2 {
					view := read()
					if view.Model != model || view.ReasoningEffort != "medium" || len(view.Options) != 2 {
						t.Fatalf("early authoritative catalog hidden: %s/%s, %d options", view.Model, view.ReasoningEffort, len(view.Options))
					}
				}
				if err := patch(read()); err != nil {
					t.Fatal(err)
				}
			case "missing catalog":
				_, err := h.svc.ModelEffort(ctx, testSession, &chat.ModelEffortChange{Revision: read().Revision, Model: &model})
				if !errors.Is(err, chat.ErrModelEffortChanged) {
					t.Fatalf("want conflict: %v", err)
				}
				view := read()
				if err := patch(view); !errors.Is(err, ports.ErrChatConfigOptionInvalid) || len(driver.calls) != 1 || len(view.Options) != 1 || view.Model != model || view.ReasoningEffort != "" {
					t.Fatalf("unconfirmed effort after refresh: calls=%v view=%+v err=%v", driver.calls, view, err)
				}
				driver.effort = "medium"
				if err := patch(read()); err != nil {
					t.Fatalf("replacement catalog: %v", err)
				}
			case "desktop model", "desktop effort":
				view := read()
				settings := h.ctrl.Settings()
				if scenario == "desktop model" {
					settings.Model = model
				} else {
					settings.ReasoningEffort = "medium"
				}
				if _, err := h.svc.SetTurnSettings(ctx, testSession, settings); err != nil {
					t.Fatal(err)
				}
				if err := patch(view); !errors.Is(err, chat.ErrModelEffortChanged) || len(driver.calls) != 0 {
					t.Fatalf("stale selection: calls=%v err=%v", driver.calls, err)
				}
				current := read()
				if scenario == "desktop model" {
					if current.Model != model || len(current.Options) != 1 || patch(current) == nil || len(driver.calls) != 0 {
						t.Fatalf("old catalog exposed: %+v", current)
					}
					driver.model = model
					if err := patch(read()); err != nil {
						t.Fatal(err)
					}
				} else if current.ReasoningEffort != "medium" {
					t.Fatalf("incorrect next effort: %+v", current)
				}
			case "same displayed effort":
				// An explicit override and the provider's implicit selection
				// can have the same label but different dispatch semantics.
				view := read()
				settings := h.ctrl.Settings()
				settings.ReasoningEffort = view.ReasoningEffort
				if _, err := h.svc.SetTurnSettings(ctx, testSession, settings); err != nil {
					t.Fatal(err)
				}
				if err := patch(view); !errors.Is(err, chat.ErrModelEffortChanged) || len(driver.calls) != 0 {
					t.Fatalf("implicit selection accepted after explicit override: calls=%v err=%v", driver.calls, err)
				}
			case "ordinary completion":
				turn, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "first", Origin: domain.MessageOriginHuman})
				if err != nil {
					t.Fatal(err)
				}
				view := read()
				driver.emit(ports.ChatEvent{Kind: ports.ChatEventAccountChanged, Account: &ports.ChatAccount{ReauthRecovered: true}},
					ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: turn.ProviderTurnID, TurnState: domain.TurnStateCompleted})
				h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool {
					return len(s.Turns) == 1 && s.Turns[0].State == domain.TurnStateCompleted
				})
				if err := patch(view); err != nil {
					t.Fatalf("ordinary completion invalidated choices: %v", err)
				}
				current := read()
				driver.emit(ports.ChatEvent{Kind: ports.ChatEventAccountChanged, Account: &ports.ChatAccount{PlanLabel: "changed"}})
				h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool {
					return s.Conversation.Account != nil && s.Conversation.Account.PlanLabel == "changed"
				})
				if err := patch(current); !errors.Is(err, chat.ErrModelEffortChanged) || len(driver.calls) != 1 {
					t.Fatalf("account change: calls=%v err=%v", driver.calls, err)
				}
			}
		})
	}
}

type pinnedClaude struct{ providerSelectors }

func (c pinnedClaude) ListConfigOptions(ctx context.Context) ([]ports.ChatConfigOption, error) {
	options, err := c.providerSelectors.ListConfigOptions(ctx)
	options[0].Choices = append(options[0].Choices, ports.ChatConfigOptionChoice{Value: "opus", Name: "Opus 5.5"})
	return options, err
}

func (c pinnedClaude) ResolveModelOption(model string, selector ports.ChatConfigOption) string {
	if model == "claude-opus-5-5" && selector.ID == "model" {
		return "opus"
	}
	return model
}

func TestAndroidPinnedModelEffort(t *testing.T) {
	ctx := t.Context()
	driver := pinnedClaude{providerSelectors{&claudeDefaultsConversation{fakeConversation: newFakeConversation(), model: "opus", effort: "high"}}}
	driver.setCapabilities(ports.ChatCapabilities{ports.ChatCapabilityConfigOptions: true})
	h := newHarnessWithConversationAndStoreForHarness(t, driver, func(st *sqlite.Store) chat.Store { return st }, domain.HarnessClaudeCode)
	pin := func(model string) chat.ModelEffort {
		t.Helper()
		settings := h.ctrl.Settings()
		settings.Model = model
		if _, err := h.svc.SetTurnSettings(ctx, testSession, settings); err != nil {
			t.Fatal(err)
		}
		view, err := h.svc.ModelEffort(ctx, testSession, nil)
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	const full = "claude-opus-5-5"
	alias := pin("opus")
	view := pin(full)
	if view.Model != "opus" || view.ReasoningEffort != "high" || len(view.Options) != 2 {
		t.Fatalf("pinned model lost its matching selector: %q/%q (%d options)", view.Model, view.ReasoningEffort, len(view.Options))
	}
	low := "low"
	change := chat.ModelEffortChange{Revision: alias.Revision, ReasoningEffort: &low}
	if _, err := h.svc.ModelEffort(ctx, testSession, &change); !errors.Is(err, chat.ErrModelEffortChanged) || len(driver.calls) != 0 {
		t.Fatalf("stale alias accepted: %v, %v", err, driver.calls)
	}
	change.Revision = view.Revision
	updated, err := h.svc.ModelEffort(ctx, testSession, &change)
	if err != nil || updated.Model != "opus" || updated.ReasoningEffort != low || len(driver.calls) != 1 || driver.calls[0] != "effort:low" {
		t.Fatalf("effort-only edit: %v, %v", err, driver.calls)
	}
	if _, err := h.svc.Send(ctx, testSession, ports.ChatUserMessage{Text: "next", Origin: domain.MessageOriginHuman}); err != nil {
		t.Fatal(err)
	}
	if sent := driver.sentMessages()[0].Settings; sent.Model != full || sent.Effort != low || h.ctrl.Settings().Model != full {
		t.Fatalf("lost pinned model on dispatch: %+v", sent)
	}
}
