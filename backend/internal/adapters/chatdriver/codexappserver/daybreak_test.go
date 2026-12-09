package codexappserver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/persistenthost"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestDaybreakReconnectUsesNativeThreadModel(t *testing.T) {
	for _, live := range []bool{false, true} {
		t.Run(map[bool]string{false: "cold resume", true: "live reconnect"}[live], func(t *testing.T) {
			d, server := newTestDriver(t)
			server.reply("thread/read", `{"thread":{"id":"thread-1","daybreakEnabled":true,"model":"native-model"}}`)
			server.reply("model/list", `{"data":[{"id":"native-model","availableAccessPrograms":{"cyber":["daybreakBlue"]}}]}`)
			if live {
				server.replyError("initialize", -32600, "Already initialized")
				proc, err := d.spawn(context.Background(), "codex", "/tmp/ws", nil)
				if err != nil {
					t.Fatal(err)
				}
				d.persistent = true
				d.connectHost = func(context.Context, persistenthost.Config) (*persistenthost.Transport, error) {
					return &persistenthost.Transport{Stdin: proc.stdin, Stdout: proc.stdout, Reconnected: true, NextRequestID: 41}, nil
				}
			}
			conv, err := d.Resume(context.Background(), ports.ChatResumeConfig{SessionID: "daybreak-resume", ProviderConversationID: "thread-1", WorkspacePath: t.TempDir(), DataDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = conv.Close() })
			if _, err := conv.SendTurn(context.Background(), ports.ChatUserMessage{Text: "continue"}); err != nil {
				t.Fatal(err)
			}
			request := server.awaitFrame(func(f frame) bool { return f.Method == "turn/start" })
			if !strings.Contains(string(request.Params), `"cyberAccessProgram":"daybreakBlue"`) {
				t.Fatalf("turn/start=%s", request.Params)
			}
		})
	}
}

func daybreakConversation(t *testing.T, choice string) (*conversation, *scriptedServer) {
	t.Helper()
	d, server := newTestDriver(t)
	server.reply("thread/read", `{"thread":{"id":"thread-1","daybreakEnabled":`+choice+`}}`)
	server.reply("model/list", `{"data":[{"id":"gpt-test","availableAccessPrograms":{"cyber":["standard","daybreakBlue"]}}]}`)
	opened, err := d.Start(context.Background(), ports.ChatStartConfig{WorkspacePath: "/tmp/ws"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	return opened.(*conversation), server
}

func TestDaybreakTurnSelection(t *testing.T) {
	for _, tc := range []struct{ name, choice, model, catalog, want, failure string }{
		{name: "enabled blue", choice: "true", want: "daybreakBlue"},
		{name: "explicit off", choice: "false", want: "standard"},
		{name: "unset", choice: "null", want: "standard"},
		{name: "changed model", choice: "true", model: "different", failure: "not available"},
		{name: "red catalog", choice: "true", catalog: `{"data":[{"id":"gpt-test","availableAccessPrograms":{"cyber":["daybreakRed"]}}]}`, want: "daybreakRed"},
		{name: "catalog alias", choice: "true", model: "alias", catalog: `{"data":[{"id":"gpt-test","model":"alias","availableAccessPrograms":{"cyber":["daybreakBlue"]}}]}`, want: "daybreakBlue"},
		{name: "missing access", choice: "true", catalog: `{"data":[{"id":"gpt-test"}]}`, failure: "not available"},
		{name: "hidden model", choice: "true", catalog: `{"data":[{"id":"gpt-test","hidden":true,"availableAccessPrograms":{"cyber":["daybreakBlue"]}}]}`, failure: "not available"},
		{name: "malformed choice", choice: `"true"`, failure: "read Codex Daybreak setting"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conv, server := daybreakConversation(t, tc.choice)
			if tc.catalog != "" {
				server.reply("model/list", tc.catalog)
			}
			_, err := conv.SendTurn(context.Background(), ports.ChatUserMessage{Text: "hello", Settings: ports.ChatTurnSettings{Model: tc.model}})
			if tc.failure != "" {
				if err == nil || !strings.Contains(err.Error(), tc.failure) {
					t.Fatalf("error = %v, want %s", err, tc.failure)
				}
				if server.sentMethod("turn/start") {
					t.Fatal("started a turn after failing to select Daybreak")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			frame := server.awaitFrame(func(f frame) bool { return f.Method == "turn/start" })
			var params map[string]any
			if err := json.Unmarshal(frame.Params, &params); err != nil {
				t.Fatal(err)
			}
			if params["cyberAccessProgram"] != tc.want {
				t.Fatalf("turn/start = %s", frame.Params)
			}
		})
	}
}

func TestDaybreakConfigOptionPersistsWithoutTurn(t *testing.T) {
	conv, server := daybreakConversation(t, "false")
	options, err := conv.ListConfigOptions(context.Background())
	if err != nil || len(options) != 1 || *options[0].Current.Boolean {
		t.Fatalf("options=%+v err=%v", options, err)
	}
	on := true
	server.reply("thread/metadata/update", `{"thread":{"id":"thread-1","daybreakEnabled":true}}`)
	options, err = conv.SetConfigOption(context.Background(), "daybreak", ports.ChatConfigOptionValue{Boolean: &on})
	if err != nil || len(options) != 1 || !*options[0].Current.Boolean {
		t.Fatalf("options=%+v err=%v", options, err)
	}
	frame := server.awaitFrame(func(f frame) bool { return f.Method == "thread/metadata/update" })
	var params map[string]any
	_ = json.Unmarshal(frame.Params, &params)
	if params["daybreakEnabled"] != true || params["threadId"] != "thread-1" {
		t.Fatalf("update = %s", frame.Params)
	}
	if server.sentMethod("turn/start") {
		t.Fatal("setting started an agent turn")
	}
	// Fresh reads, including after a reconnect, use native state rather than a
	// controller-local cache. A native terminal change is visible too.
	server.reply("thread/read", `{"thread":{"id":"thread-1","daybreakEnabled":true}}`)
	options, err = conv.ListConfigOptions(context.Background())
	if err != nil || !*options[0].Current.Boolean {
		t.Fatalf("options=%+v err=%v", options, err)
	}
	server.reply("thread/read", `{"thread":{"id":"thread-1","daybreakEnabled":false}}`)
	options, err = conv.ListConfigOptions(context.Background())
	if err != nil || *options[0].Current.Boolean {
		t.Fatalf("options=%+v err=%v", options, err)
	}
}

func TestDaybreakConfigFailures(t *testing.T) {
	for _, tc := range []struct {
		name, catalog, response string
		on                      bool
		invalid                 bool
	}{
		{name: "unavailable account", on: true, catalog: `{"data":[]}`, invalid: true},
		{name: "off without entitlement", on: false, catalog: `{"data":[]}`, response: `{"thread":{"id":"thread-1","daybreakEnabled":false}}`},
		{name: "unconfirmed save", on: true, response: `{"thread":{"id":"thread-1","daybreakEnabled":false}}`},
		{name: "wrong thread", on: true, response: `{"thread":{"id":"other","daybreakEnabled":true}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conv, server := daybreakConversation(t, "true")
			if tc.catalog != "" {
				server.reply("model/list", tc.catalog)
			}
			server.reply("thread/metadata/update", tc.response)
			_, err := conv.SetConfigOption(context.Background(), "daybreak", ports.ChatConfigOptionValue{Boolean: &tc.on})
			if tc.name == "off without entitlement" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil {
				t.Fatal("accepted an unsupported/unconfirmed setting")
			}
			if tc.invalid && !errors.Is(err, ports.ErrChatConfigOptionInvalid) {
				t.Fatalf("wrong error: %v", err)
			}
			if tc.invalid && server.sentMethod("thread/metadata/update") {
				t.Fatal("wrote unsupported preference")
			}
		})
	}
}

func TestDaybreakDefaultAndPagination(t *testing.T) {
	conv, server := daybreakConversation(t, "null")
	server.reply("config/read", `{"config":{"daybreak":true}}`)
	server.respondSequence("model/list", `{"data":[],"nextCursor":"next"}`, `{"data":[{"id":"gpt-test","availableAccessPrograms":{"cyber":["daybreakBlue"]}}]}`)
	if _, err := conv.SendTurn(context.Background(), ports.ChatUserMessage{Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	frame := server.awaitFrame(func(f frame) bool { return f.Method == "turn/start" })
	if !strings.Contains(string(frame.Params), `"cyberAccessProgram":"daybreakBlue"`) {
		t.Fatalf("params=%s", frame.Params)
	}
}

func TestDaybreakReadFailureNeverStartsTurn(t *testing.T) {
	conv, server := daybreakConversation(t, "false")
	server.replyError("thread/read", -32603, "unavailable")
	if _, err := conv.SendTurn(context.Background(), ports.ChatUserMessage{Text: "hello"}); err == nil {
		t.Fatal("ignored failed read")
	}
	if server.sentMethod("turn/start") {
		t.Fatal("started turn with unknown preference")
	}
}

func TestDaybreakUnsupportedAndEphemeral(t *testing.T) {
	for _, ephemeral := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing metadata", true: "ephemeral"}[ephemeral], func(t *testing.T) {
			conv, server := daybreakConversation(t, "true")
			conv.ephemeral = ephemeral
			server.reply("thread/read", `{"thread":{"id":"thread-1"}}`)
			options, err := conv.ListConfigOptions(context.Background())
			if err != nil || len(options) != 0 {
				t.Fatalf("options=%+v err=%v", options, err)
			}
			if _, err := conv.SendTurn(context.Background(), ports.ChatUserMessage{Text: "hello"}); err != nil {
				t.Fatal(err)
			}
			frame := server.awaitFrame(func(f frame) bool { return f.Method == "turn/start" })
			if strings.Contains(string(frame.Params), "cyberAccessProgram") {
				t.Fatalf("params=%s", frame.Params)
			}
		})
	}
}
