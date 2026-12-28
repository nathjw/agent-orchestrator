package codexappserver

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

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
			Mode     string         `json:"mode"`
			Settings map[string]any `json:"settings"`
		} `json:"collaborationMode"`
	}
	if err := json.Unmarshal(request.Params, &params); err != nil {
		t.Fatal(err)
	}
	if params.CollaborationMode == nil || params.CollaborationMode.Mode != "default" {
		t.Fatalf("Plan=false after a cold resume did not clear a persisted plan mode: %s", request.Params)
	}
	if params.CollaborationMode.Settings["reasoning_effort"] != "low" || srv.sentMethod("model/list") {
		t.Fatalf("cold resume lost the thread effort before any catalog read: %s", request.Params)
	}
}

func TestAndroidFreshPlanModelEffort(t *testing.T) {
	for _, tc := range []struct {
		name, model string
		catalog     bool
		want        any
	}{
		{"original before read", "", false, "high"},
		{"other before read", "plain", false, nil},
		{"original without effort", "atlas", true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, srv := newTestDriver(t)
			srv.reply("thread/start", `{"thread":{"id":"thread-1"},"model":"atlas","reasoningEffort":"high"}`)
			srv.reply("model/list", `{"data":[{"id":"atlas","defaultReasoningEffort":"low","supportedReasoningEfforts":[]}]}`)
			conv, err := d.Start(t.Context(), ports.ChatStartConfig{WorkspacePath: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conv.Close() }()
			if tc.catalog {
				if _, err := conv.(ports.ChatModelLister).ListModels(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := conv.SendTurn(t.Context(), ports.ChatUserMessage{Text: "plan", Settings: ports.ChatTurnSettings{Model: tc.model, Plan: true}}); err != nil {
				t.Fatal(err)
			}
			request := srv.awaitFrame(func(f frame) bool { return f.Method == "turn/start" })
			var params struct {
				CollaborationMode struct {
					Mode     string
					Settings map[string]any
				}
			}
			if err := json.Unmarshal(request.Params, &params); err != nil {
				t.Fatal(err)
			}
			if params.CollaborationMode.Mode != "plan" || params.CollaborationMode.Settings["reasoning_effort"] != tc.want || srv.sentMethod("model/list") != tc.catalog {
				t.Fatalf("unexpected mode settings: %s", request.Params)
			}
		})
	}
}

func TestAndroidPlanModelEffort(t *testing.T) {
	d, srv := newTestDriver(t)
	srv.reply("thread/start", `{"thread":{"id":"thread-1"},"model":"atlas","reasoningEffort":"high","cwd":"/tmp/ws"}`)
	srv.reply("model/list", `{"data":[{"id":"plain","defaultReasoningEffort":"low","supportedReasoningEfforts":[]},{"id":"atlas","defaultReasoningEffort":"low","supportedReasoningEfforts":[]}]}`)
	conv, err := d.Start(t.Context(), ports.ChatStartConfig{WorkspacePath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conv.Close() }()
	models, err := conv.(ports.ChatModelLister).ListModels(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range models {
		if m.DefaultEffort != "" {
			t.Errorf("unexpected effort for %s: %s", m.ID, m.DefaultEffort)
		}
	}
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
	srv.reply("model/list", `{"data":[{"id":"atlas","defaultReasoningEffort":"low","supportedReasoningEfforts":[{"reasoningEffort":"low"},{"reasoningEffort":"medium"}]},{"id":"river","defaultReasoningEffort":"deep","supportedReasoningEfforts":[{"reasoningEffort":"high"},{"reasoningEffort":"deep"}]}]}`)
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

func TestAndroidReconnectModelEffort(t *testing.T) {
	d, srv := newTestDriver(t)
	srv.replyError("initialize", -32600, "Already initialized")
	srv.reply("model/list", `{"data":[{"id":"atlas","isDefault":true,"defaultReasoningEffort":"medium","supportedReasoningEfforts":[{"reasoningEffort":"medium"}]}]}`)
	proc, err := d.spawn(t.Context(), "codex", "/tmp/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	d.persistent = true
	d.connectHost = func(context.Context, persistenthost.Config) (*persistenthost.Transport, error) {
		return &persistenthost.Transport{Stdin: proc.stdin, Stdout: proc.stdout, Reconnected: true, NextRequestID: 41}, nil
	}
	// The surviving server still has River/high. Both stored overrides
	// were cleared before the queued message could be dispatched.
	conv, err := d.Resume(t.Context(), ports.ChatResumeConfig{SessionID: "live-default", ProviderConversationID: "thread-1", DataDir: t.TempDir(), WorkspacePath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conv.Close() }()
	if _, err := conv.SendTurn(t.Context(), ports.ChatUserMessage{Text: "queued"}); err != nil {
		t.Fatal(err)
	}
	sent := srv.awaitFrame(func(f frame) bool { return f.Method == "turn/start" })
	var params struct {
		Model, Effort     string
		CollaborationMode struct{ Settings map[string]any }
	}
	if err := json.Unmarshal(sent.Params, &params); err != nil {
		t.Fatal(err)
	}
	if params.Model != "atlas" || params.Effort != "medium" || params.CollaborationMode.Settings["model"] != "atlas" || params.CollaborationMode.Settings["reasoning_effort"] != "medium" {
		t.Fatalf("default reset lost on reconnect: %s", sent.Params)
	}
	if srv.sentMethod("thread/start") || srv.sentMethod("thread/resume") {
		t.Fatal("reopened a live thread")
	}
}

// Exercise the actual host attachment boundary with a synthetic app-server.
// Its generic default is River/low, but the opened thread uses Atlas/medium.
func TestAndroidLiveDefaultModelEffort(t *testing.T) {
	if os.Getenv("AO_TEST_CODEX_DEFAULTS") == "1" {
		serveDefaultModelFixture()
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cfg := ports.ChatStartConfig{
		SessionID: "model-reset", WorkspacePath: t.TempDir(), DataDir: t.TempDir(),
		Env: map[string]string{"AO_TEST_CODEX_DEFAULTS": "1"},
	}
	defer func() { _ = persistenthost.Shutdown(context.Background(), cfg.DataDir, string(cfg.SessionID)) }()
	d := New(fakePlugin{bin: os.Args[0]}, nil)
	d.connectHost = func(ctx context.Context, config persistenthost.Config) (*persistenthost.Transport, error) {
		config.Argv = []string{os.Args[0], "-test.run=^TestAndroidLiveDefaultModelEffort$"}
		return persistenthost.ConnectOrStart(ctx, config)
	}
	first, err := d.Start(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Close() }()
	ref, err := first.SendTurn(ctx, ports.ChatUserMessage{Text: "running", Settings: ports.ChatTurnSettings{Model: "river", Effort: "high"}})
	if err != nil || ref.ProviderTurnID != "river/high" {
		t.Fatalf("first turn: %+v, %v", ref, err)
	}
	models, err := first.(ports.ChatModelLister).ListModels(ctx)
	if err != nil || len(models) != 2 || !models[0].Default || models[0].DefaultEffort != "medium" {
		t.Fatalf("picker defaults: %+v, %v", models, err)
	}
	// The picker clears both stored overrides. Detach before the queue drains.
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	resumed, err := d.Reconnect(ctx, ports.ChatResumeConfig{SessionID: cfg.SessionID, WorkspacePath: cfg.WorkspacePath, DataDir: cfg.DataDir, ProviderConversationID: first.ProviderConversationID()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resumed.Close() }()
	if !resumed.(ports.ChatLiveReconnector).ReconnectedLive() {
		t.Fatal("provider was replaced")
	}
	ref, err = resumed.SendTurn(ctx, ports.ChatUserMessage{Text: "queued"})
	if err != nil || ref.ProviderTurnID != "atlas/medium" {
		t.Fatalf("queued turn: %+v, %v", ref, err)
	}
}

func serveDefaultModelFixture() {
	scanner := bufio.NewScanner(os.Stdin)
	initialized := false
	for scanner.Scan() {
		var req struct {
			ID     json.RawMessage
			Method string
			Params struct{ Model, Effort string }
		}
		if json.Unmarshal(scanner.Bytes(), &req) != nil || req.ID == nil {
			continue
		}
		result := `{}`
		switch req.Method {
		case "initialize":
			if initialized {
				fmt.Printf(`{"id":%s,"error":{"code":-32600,"message":"Already initialized"}}`+"\n", req.ID)
				continue
			}
			initialized = true
			result = `{"userAgent":"fixture"}`
		case "thread/start":
			result = `{"thread":{"id":"live"},"model":"atlas","reasoningEffort":"medium"}`
		case "thread/read":
			result = `{"thread":{"id":"live"}}`
		case "model/list":
			result = `{"data":[{"id":"atlas","defaultReasoningEffort":"low","supportedReasoningEfforts":[{"reasoningEffort":"low"},{"reasoningEffort":"medium"}]},{"id":"river","isDefault":true,"defaultReasoningEffort":"low","supportedReasoningEfforts":[{"reasoningEffort":"low"},{"reasoningEffort":"high"}]}]}`
		case "turn/start":
			result = fmt.Sprintf(`{"turn":{"id":%q}}`, req.Params.Model+"/"+req.Params.Effort)
		}
		fmt.Printf(`{"id":%s,"result":%s}`+"\n", req.ID, result)
	}
}
