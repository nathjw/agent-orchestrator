package codexappserver

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/persistenthost"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestCodexReconnectStatesPlanModeOnTheNextTurn(t *testing.T) {
	d, srv := newTestDriver(t)
	srv.replyError("initialize", -32600, "Already initialized")
	proc, err := d.spawn(context.Background(), "codex", "/tmp/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	d.persistent = true
	d.connectHost = func(_ context.Context, _ persistenthost.Config) (*persistenthost.Transport, error) {
		return &persistenthost.Transport{Stdin: proc.stdin, Stdout: proc.stdout, Reconnected: true, NextRequestID: 41}, nil
	}
	resumed, err := d.Resume(context.Background(), ports.ChatResumeConfig{
		SessionID: "plan-reconnect", ProviderConversationID: "thread-1", DataDir: t.TempDir(), WorkspacePath: t.TempDir(), Model: "gpt-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resumed.Close() }()
	if _, err := resumed.SendTurn(context.Background(), ports.ChatUserMessage{Text: "Implement the plan", Settings: ports.ChatTurnSettings{Model: "gpt-test", Plan: false}}); err != nil {
		t.Fatal(err)
	}
	request := srv.awaitFrame(func(f frame) bool { return f.Method == "turn/start" })
	var params struct {
		CollaborationMode *struct {
			Mode string `json:"mode"`
		} `json:"collaborationMode"`
	}
	if err := json.Unmarshal(request.Params, &params); err != nil {
		t.Fatal(err)
	}
	if params.CollaborationMode == nil || params.CollaborationMode.Mode != "default" {
		t.Fatalf("Plan=false after reconnect did not clear sticky plan mode: collaborationMode=%s", request.Params)
	}
}

func TestCodexReconnectLeavesAFastTierTheThreadMayStillBeOn(t *testing.T) {
	for _, tt := range []struct {
		name, config string
		wantNull     bool
	}{
		{"no configured tier", `{"config":{}}`, true},
		{"the user's configured tier", `{"config":{"service_tier":"fast"}}`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d, srv := newTestDriver(t)
			srv.replyError("initialize", -32600, "Already initialized")
			srv.respondTo("config/read", tt.config)
			proc, err := d.spawn(context.Background(), "codex", "/tmp/ws", nil)
			if err != nil {
				t.Fatal(err)
			}
			d.persistent = true
			d.connectHost = func(_ context.Context, _ persistenthost.Config) (*persistenthost.Transport, error) {
				return &persistenthost.Transport{Stdin: proc.stdin, Stdout: proc.stdout, Reconnected: true, NextRequestID: 41}, nil
			}
			resumed, err := d.Resume(context.Background(), ports.ChatResumeConfig{
				SessionID: "fast-reconnect", ProviderConversationID: "thread-1", DataDir: t.TempDir(), WorkspacePath: t.TempDir(), Model: "gpt-test",
			})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resumed.Close() }()
			if _, err := resumed.SendTurn(context.Background(), ports.ChatUserMessage{Text: "not fast", Settings: ports.ChatTurnSettings{Model: "gpt-test"}}); err != nil {
				t.Fatal(err)
			}
			request := srv.awaitFrame(func(f frame) bool { return f.Method == "turn/start" })
			var params map[string]json.RawMessage
			if err := json.Unmarshal(request.Params, &params); err != nil {
				t.Fatal(err)
			}
			tier, sent := params["serviceTier"]
			if tt.wantNull && (!sent || string(tier) != "null") {
				t.Fatalf("Fast off after reconnect sent serviceTier=%s (sent %v), want an explicit null", tier, sent)
			}
			if !tt.wantNull && sent {
				t.Fatalf("serviceTier = %s, want it left to the user's config", tier)
			}
		})
	}
}

func TestCodexColdResumeStatesPlanModeOnTheNextTurn(t *testing.T) {
	d, srv := newTestDriver(t)
	srv.respondTo("thread/resume", `{"thread":{"id":"thread-1"},"model":"gpt-test","reasoningEffort":"low"}`)
	resumed, err := d.Resume(context.Background(), ports.ChatResumeConfig{
		SessionID: "cold-plan", ProviderConversationID: "thread-1", WorkspacePath: t.TempDir(), DataDir: t.TempDir(), Model: "gpt-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resumed.Close() }()
	if _, err := resumed.SendTurn(context.Background(), ports.ChatUserMessage{Text: "Implement the plan", Settings: ports.ChatTurnSettings{Model: "gpt-test", Plan: false}}); err != nil {
		t.Fatal(err)
	}
	request := srv.awaitFrame(func(f frame) bool { return f.Method == "turn/start" })
	var params struct {
		CollaborationMode *struct {
			Mode string `json:"mode"`
		} `json:"collaborationMode"`
	}
	if err := json.Unmarshal(request.Params, &params); err != nil {
		t.Fatal(err)
	}
	if params.CollaborationMode == nil || params.CollaborationMode.Mode != "default" {
		t.Fatalf("Plan=false after a cold resume did not clear a persisted plan mode: %s", request.Params)
	}
}

func TestAndroidPlanModelEffort(t *testing.T) {
	d, srv := newTestDriver(t)
	srv.reply("thread/start", `{"thread":{"id":"thread-1"},"model":"atlas","reasoningEffort":"high","cwd":"/tmp/ws"}`)
	conv, err := d.Start(t.Context(), ports.ChatStartConfig{WorkspacePath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conv.Close() }()
	_, err = conv.SendTurn(t.Context(), ports.ChatUserMessage{Text: "plan", Settings: ports.ChatTurnSettings{Model: "plain", Plan: true}})
	if err != nil {
		t.Fatal(err)
	}
	frame := srv.awaitFrame(func(f frame) bool { return f.Method == "turn/start" })
	var params struct {
		Model, Effort     string
		CollaborationMode struct {
			Mode     string
			Settings map[string]any
		}
	}
	if err := json.Unmarshal(frame.Params, &params); err != nil {
		t.Fatal(err)
	}
	mode := params.CollaborationMode
	if params.Model != "plain" || params.Effort != "" || mode.Mode != "plan" || mode.Settings["model"] != "plain" || mode.Settings["reasoning_effort"] != nil {
		t.Fatalf("unexpected next turn: %+v", params)
	}
}

func TestAndroidDefaultModelEffort(t *testing.T) {
	d, srv := newTestDriver(t)
	srv.reply("thread/start", `{"thread":{"id":"thread-1"},"model":"atlas","reasoningEffort":"medium","cwd":"/tmp/ws"}`)
	srv.reply("model/list", `{"data":[{"id":"atlas","defaultReasoningEffort":"low"},{"id":"river","defaultReasoningEffort":"deep"}]}`)
	conv, err := d.Start(t.Context(), ports.ChatStartConfig{WorkspacePath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conv.Close() }()
	if _, err := conv.(ports.ChatModelLister).ListModels(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct{ id, model, effort, wantModel, wantEffort string }{
		{"switch", "river", "high", "river", "high"},
		{"reset", "", "", "atlas", "medium"},
		{"override", "river", "high", "river", "high"},
		{"effort only", "river", "", "river", "deep"},
	} {
		msg := ports.ChatUserMessage{Text: step.id, ClientMessageID: step.id, Settings: ports.ChatTurnSettings{Model: step.model, Effort: step.effort}}
		if _, err := conv.SendTurn(t.Context(), msg); err != nil {
			t.Fatal(err)
		}
		var params struct{ ClientUserMessageID, Model, Effort string }
		sent := srv.awaitFrame(func(f frame) bool {
			return f.Method == "turn/start" && json.Unmarshal(f.Params, &params) == nil && params.ClientUserMessageID == step.id
		})
		if params.Model != step.wantModel || params.Effort != step.wantEffort {
			t.Errorf("%s: want %s/%s, got %s", step.id, step.wantModel, step.wantEffort, sent.Params)
		}
	}
}
