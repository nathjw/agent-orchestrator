package nativeevents

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func testReceipt(event string, at time.Time) Receipt {
	return Receipt{SessionID: "worker-1", Body: json.RawMessage(`{"event":"` + event + `"}`), Signal: ports.ActivitySignal{
		ExpectedHarness: domain.HarnessDeepSeek, LaunchID: "launch-one", AgentSessionID: "native-one", CoordinationProtocol: 1,
		Event: event, Timestamp: at, CoordinationID: "work:request-one", ProviderTurnID: "turn-one",
	}}
}

func TestReceiptsSurviveFailedDeliveryAndDrainInOriginalOrder(t *testing.T) {
	ctx, data := context.Background(), t.TempDir()
	now := time.Now().UTC()
	if err := Append(data, testReceipt("stop", now.Add(time.Second))); err != nil {
		t.Fatal(err)
	}
	if err := Append(data, testReceipt("user-prompt-submit", now)); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("daemon unavailable")
	if err := Drain(ctx, data, func(context.Context, Receipt) error { return failure }); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	var events []string
	if err := Drain(ctx, data, func(_ context.Context, r Receipt) error {
		events = append(events, r.Signal.Event)
		if r.Signal.LaunchID != "launch-one" || r.Signal.CoordinationID != "work:request-one" || r.Signal.Timestamp.Before(now) {
			t.Fatal("receipt changed during recovery", r)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0] != "user-prompt-submit" || events[1] != "stop" {
		t.Fatal(events)
	}
	if err := Drain(ctx, data, func(context.Context, Receipt) error { t.Fatal("acknowledged receipt replayed"); return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestSpoolRejectsForeignControllerOversizedAndSymlinkReceipts(t *testing.T) {
	data := t.TempDir()
	receipt := testReceipt("stop", time.Now())
	receipt.Signal.ControllerGeneration = "chat-owner"
	if err := Append(data, receipt); err == nil {
		t.Fatal("accepted a Chat controller as a native event")
	}
	receipt.Signal.ControllerGeneration = ""
	receipt.Body = json.RawMessage(`"` + string(make([]byte, maxReceiptBytes)) + `"`)
	if err := Append(data, receipt); err == nil {
		t.Fatal("accepted oversized/invalid body")
	}
	receipt = testReceipt("stop", time.Now())
	if err := Append(data, receipt); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(outside, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(data, "native-events", "0000.json")); err != nil {
		t.Skip("symlink unavailable", err)
	}
	if err := Drain(context.Background(), data, func(context.Context, Receipt) error { t.Fatal("followed a symlink"); return nil }); err == nil {
		t.Fatal("accepted symlink receipt")
	}
	if body, err := os.ReadFile(outside); err != nil || string(body) != `{}` {
		t.Fatal("modified outside file", err)
	}
}
