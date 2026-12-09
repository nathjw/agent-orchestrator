package chat_test

import (
	"context"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type daybreakTestConversation struct{ *fakeConversation }

func (c *daybreakTestConversation) ListConfigOptions(context.Context) ([]ports.ChatConfigOption, error) {
	enabled := false
	return []ports.ChatConfigOption{{ID: "daybreak", Type: ports.ChatConfigOptionBoolean, Current: ports.ChatConfigOptionValue{Boolean: &enabled}}}, nil
}

func (c *daybreakTestConversation) SetConfigOption(_ context.Context, id string, value ports.ChatConfigOptionValue) ([]ports.ChatConfigOption, error) {
	return []ports.ChatConfigOption{{ID: id, Type: ports.ChatConfigOptionBoolean, Current: value}}, nil
}

func TestDaybreakPreservesTurnSettings(t *testing.T) {
	conv := &daybreakTestConversation{fakeConversation: newFakeConversation()}
	h := newHarnessWithConversation(t, conv)
	ctx := context.Background()
	want := domain.ConversationSettings{Model: "gpt-test", ReasoningEffort: "high", ApprovalMode: domain.PermissionModeAcceptEdits, FastMode: true, PlanMode: true}
	if _, err := h.svc.SetTurnSettings(ctx, testSession, want); err != nil {
		t.Fatal(err)
	}
	enabled := true
	options, err := h.svc.SetConfigOption(ctx, testSession, "daybreak", ports.ChatConfigOptionValue{Boolean: &enabled})
	if err != nil {
		t.Fatal(err)
	}
	if len(options) != 1 || options[0].Current.Boolean == nil || !*options[0].Current.Boolean {
		t.Fatalf("options=%+v", options)
	}
	controller, err := h.svc.Controller(testSession)
	if err != nil {
		t.Fatal(err)
	}
	if got := controller.Settings(); got != want {
		t.Fatalf("turn settings changed: got %+v, want %+v", got, want)
	}
	stored, err := h.st.ConversationForSession(ctx, testSession)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Settings.Model != want.Model || stored.Settings.ReasoningEffort != want.ReasoningEffort || stored.Settings.ApprovalMode != want.ApprovalMode {
		t.Fatalf("stored settings changed: %+v", stored.Settings)
	}
	if len(conv.sentMessages()) != 0 {
		t.Fatal("setting dispatched an agent turn")
	}
}
