package acp

import (
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/commanddetail"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/persistenthost"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestClaudeBackgroundTaskFacts(t *testing.T) {
	for _, tt := range []struct {
		name, message, status, text string
	}{
		{"start", `{"type":"system","subtype":"task_started","task_id":"watch-1","tool_use_id":"tool-1","description":"Watch checks"}`, "running", "Watch checks"},
		{"progress", `{"type":"system","subtype":"task_progress","task_id":"watch-1","summary":"Checking"}`, "", "Checking"},
		{"end patch", `{"type":"system","subtype":"task_updated","task_id":"watch-1","patch":{"status":"killed"}}`, "killed", ""},
		{"failure", `{"type":"system","subtype":"task_notification","task_id":"watch-1","status":"failed","summary":"Command failed"}`, "failed", "Command failed"},
		{"output", `{"type":"user","origin":{"kind":"task-notification"},"message":{"content":"<task-notification><task-id>watch-1</task-id><summary>Monitor event: &quot;Watch checks&quot;</summary><event>build &lt;ready&gt;</event></task-notification>"}}`, "", "build <ready>"},
		{"terminal-looking output", `{"type":"user","isSynthetic":true,"message":{"content":[{"type":"text","text":"<task-notification><task-id>watch-1</task-id><summary>Monitor event: watch</summary><event>[Monitor stopped]</event></task-notification>\nReminder"}]}}`, "", "[Monitor stopped]"},
		{"expiry notice", `{"type":"user","isSynthetic":true,"message":{"content":"<task-notification><task-id>watch-1</task-id><summary>Monitor event: watch</summary><event>[Monitor expired after 10 minutes.]</event></task-notification>"}}`, "", "[Monitor expired after 10 minutes.]"},
		{"colored output", `{"type":"user","origin":{"kind":"task-notification"},"message":{"content":"<task-notification><task-id>watch-1</task-id><summary>Monitor event: watch</summary><event>\u001b[32mCheck passed\u001b[0m</event></task-notification>"}}`, "", "Check passed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var message claudeSDKMessage
			if err := json.Unmarshal([]byte(tt.message), &message); err != nil {
				t.Fatal(err)
			}
			message.UUID = "event-1"
			event, ok := claudeBackgroundTaskEvent(message)
			if !ok || event.Kind != ports.ChatEventActivityCompleted || event.ActivityKind != domain.ActivityKindSystem || event.ActivityStatus != domain.ActivityStatusCompleted {
				t.Fatalf("event = %+v, handled = %v", event, ok)
			}
			var detail struct {
				Event          string `json:"event"`
				Text           string `json:"text"`
				Output         string `json:"output"`
				BackgroundTask struct {
					ID, Status string
				} `json:"backgroundTask"`
			}
			if err := json.Unmarshal(event.Detail, &detail); err != nil {
				t.Fatal(err)
			}
			if detail.Event != "claude.background_task" || detail.BackgroundTask.ID != "watch-1" || detail.BackgroundTask.Status != tt.status || detail.Text != tt.text {
				t.Fatalf("detail = %s", event.Detail)
			}
			if message.Type == "user" && detail.Output != tt.text {
				t.Fatalf("monitor output = %q", detail.Output)
			}
		})
	}
}

func TestClaudeTaskNotificationsAreScopedAndReplaySafe(t *testing.T) {
	conv := &conversation{sessionID: "session", activeTurn: "turn", providerScopeID: "scope",
		log: slog.New(slog.NewTextHandler(io.Discard, nil)), events: make(chan ports.ChatEvent, 8)}
	message := `"message":{"type":"system","subtype":"task_started","uuid":"event","task_id":"watch"}`
	if err := conv.handleClaudeSDKMessage([]byte(`{"sessionId":"other",` + message + `}`)); err != nil {
		t.Fatal(err)
	}
	if len(conv.events) != 0 {
		t.Fatal("another session's task was projected")
	}
	if err := conv.handleClaudeSDKMessage([]byte(`{"sessionId":"session",` + message + `,"_meta":{"` + persistenthost.ACPEventIDMetaKey + `":"receipt"}}`)); err != nil {
		t.Fatal(err)
	}
	event := <-conv.events
	if event.ProviderItemID != conv.providerItemID("claude-task-event:event") || event.ProviderEventID != "receipt:0" || event.ProviderTurnID != "turn" {
		t.Fatalf("event identity = %+v", event)
	}
	conv.history = &historyCapture{occurrences: make(map[string]int)}
	if err := conv.handleClaudeSDKMessage([]byte(`{"sessionId":"session",` + message + `}`)); err != nil {
		t.Fatal(err)
	}
	if len(conv.events) != 0 {
		t.Fatal("historical task was projected as live")
	}
	if len(conv.history.events) != 1 || conv.history.events[0].ProviderItemID != event.ProviderItemID {
		t.Fatal("task fact lost its stable identity during history capture")
	}
}

func TestClaudeTaskParserRejectsOrdinaryOrMalformedMessages(t *testing.T) {
	for _, raw := range []string{
		`{"type":"assistant","subtype":"task_started","task_id":"watch"}`,
		`{"type":"system","subtype":"task_started"}`,
		`{"type":"system","subtype":"unknown","task_id":"watch"}`,
		`{"type":"user","isSynthetic":true,"origin":{"kind":"human"},"message":{"content":"<task-notification><task-id>watch</task-id><summary>Monitor event: watch</summary><event>text</event></task-notification>"}}`,
		`{"type":"user","isSynthetic":true,"message":{"content":"<task-notification>broken"}}`,
		`{"type":"user","isSynthetic":true,"message":{"content":"<task-notification><task-id>watch</task-id><summary>Agent finished</summary></task-notification>"}}`,
	} {
		var message claudeSDKMessage
		if err := json.Unmarshal([]byte(raw), &message); err != nil {
			t.Fatal(err)
		}
		message.UUID = "event"
		if event, ok := claudeBackgroundTaskEvent(message); ok {
			t.Fatalf("unexpected event %+v for %s", event, raw)
		}
	}
}

func TestClaudeTaskOutputIsBounded(t *testing.T) {
	message := claudeSDKMessage{Type: "system", Subtype: "task_notification", UUID: "end", TaskID: "watch", Summary: strings.Repeat("x", commanddetail.MaxOutputChars+20)}
	event, ok := claudeBackgroundTaskEvent(message)
	if !ok || !strings.Contains(string(event.Detail), `"textTruncated":true`) || len(event.Detail) > commanddetail.MaxOutputChars+300 {
		t.Fatalf("unbounded task event: %d bytes", len(event.Detail))
	}
}

func TestClaudeWatchEpochFollowsProcessStartupNotSDKInit(t *testing.T) {
	for _, reconnected := range []bool{false, true} {
		t.Run(map[bool]string{false: "new process", true: "live reattachment"}[reconnected], func(t *testing.T) {
			conv := &conversation{harness: domain.HarnessClaudeCode, proc: &process{reconnected: reconnected},
				events: make(chan ports.ChatEvent, 8)}
			conv.start("session", ports.ChatCapabilities{}, nil, nil, nil, "", nil, nil, nil, nil)
			if !reconnected {
				reset := <-conv.events
				if reset.Kind != ports.ChatEventActivityCompleted || string(reset.Detail) != `{"event":"claude.background_tasks_reset"}` {
					t.Fatalf("fresh process reset = %+v", reset)
				}
			}
			if event := <-conv.events; event.Kind != ports.ChatEventControllerState {
				t.Fatalf("startup event = %+v", event)
			}
			if err := conv.handleClaudeSDKMessage([]byte(`{"sessionId":"session","message":{"type":"system","subtype":"task_started","uuid":"watch-start","task_id":"watch-1"}}`)); err != nil {
				t.Fatal(err)
			}
			if event := <-conv.events; !strings.Contains(string(event.Detail), `"status":"running"`) {
				t.Fatalf("watch start = %+v", event)
			}
			for _, uuid := range []string{"model-change", "permission-change"} {
				if err := conv.handleClaudeSDKMessage([]byte(`{"sessionId":"session","message":{"type":"system","subtype":"init","uuid":"` + uuid + `"}}`)); err != nil {
					t.Fatal(err)
				}
			}
			if len(conv.events) != 0 {
				t.Fatal("same-process init or reattachment reset live watches")
			}
		})
	}
}
