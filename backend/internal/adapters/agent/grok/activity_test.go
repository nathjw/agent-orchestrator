package grok

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Payloads are trimmed from Grok Build 2.0.31 callbacks.
func TestDeriveActivityState(t *testing.T) {
	for _, tc := range []struct {
		name, event, payload string
		want                 domain.ActivityState
		ok                   bool
	}{
		{"session start is metadata", "session-start", `{"sessionId":"s","source":"new"}`, "", false},
		{"prompt", "user-prompt-submit", `{"sessionId":"s","prompt":"hi"}`, domain.ActivityActive, true},
		{"tool", "pre-tool-use", `{"toolName":"run_terminal_command","toolUseId":"c"}`, domain.ActivityActive, true},
		{"permission prompt", "notification", `{"notificationType":"permission_prompt","message":"Tool permission requested"}`, domain.ActivityBlocked, true},
		{"idle prompt", "notification", `{"notificationType":"idle_prompt"}`, domain.ActivityIdle, true},
		{"other notification", "notification", `{"notificationType":"task_complete"}`, "", false},
		{"stop", "stop", `{"reason":"end_turn"}`, domain.ActivityIdle, true},
		{"api error", "stop-failure", `{"error":"rate_limit"}`, domain.ActivityIdle, true},
		{"interrupt", "interrupt", `{"reason":"user_interrupt","cancelledBy":"user"}`, domain.ActivityIdle, true},
		{"session end", "session-end", `{"reason":"shutdown"}`, domain.ActivityExited, true},
		{"subagent tool", "pre-tool-use", `{"toolName":"read_file","subagentType":"explore"}`, "", false},
		{"subagent end", "session-end", `{"reason":"shutdown","subagentType":"explore"}`, "", false},
		{"malformed", "notification", `not json`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := DeriveActivityState(tc.event, []byte(tc.payload))
			if got != tc.want || ok != tc.ok {
				t.Fatalf("DeriveActivityState = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestIdentifiesMainSession(t *testing.T) {
	for _, tc := range []struct {
		event, payload string
		want           bool
	}{
		{"session-start", `{"sessionId":"main"}`, true},
		{"user-prompt-submit", `{"sessionId":"child","subagentType":"explore"}`, false},
		{"notification", `{"sessionId":"either","notificationType":"permission_prompt"}`, false},
	} {
		if got := IdentifiesMainSession(tc.event, []byte(tc.payload)); got != tc.want {
			t.Errorf("IdentifiesMainSession(%s, %s) = %v, want %v", tc.event, tc.payload, got, tc.want)
		}
	}
}
