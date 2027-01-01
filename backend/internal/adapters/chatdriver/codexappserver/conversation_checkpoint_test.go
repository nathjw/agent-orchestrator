package codexappserver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/persistenthost"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Reduced from a 0.180.0 app-server recording with an isolated home and
// local Responses fixture. Only account/read simulates a subscription.
func TestConversationCheckpointProtocol(t *testing.T) {
	const login = `{"account":{"type":"chatgpt","email":"work@example.test","planType":"plus"},"requiresOpenaiAuth":true}`
	const turn = `{"id":"turn-1","items":[{"type":"userMessage","id":"1","content":[{"type":"text","text":"remember saffron","text_elements":[]}]},{"type":"agentMessage","id":"msg_1","text":"saffron"}],"itemsView":"full","status":"completed","error":null}`
	const read = `{"thread":{"id":"source","status":{"type":"notLoaded"},"turns":[` + turn + `]}}`
	const opened = `{"modelProvider":"openai","model":"gpt-test","cwd":%s,"approvalPolicy":"never","approvalsReviewer":"user","sandbox":{"type":"dangerFullAccess"},"thread":{"id":"%s","status":{"type":"idle"},"forkedFromId":%s,"turns":[%s]}}`
	d, srv := newTestDriver(t)
	cfg := ports.ChatStartConfig{WorkspacePath: t.TempDir(), CheckLaunchApproval: true, VerifyCheckpoint: true, Model: "gpt-test", Permissions: domain.PermissionModeDefault}
	cfg.ExpectedCheckpointLogin = domain.CheckpointLoginFingerprint("work@example.test")
	t.Run("saved login changed before start", func(t *testing.T) {
		d, srv := newTestDriver(t)
		srv.reply("account/read", strings.ReplaceAll(login, "work@", "other@"))
		conv, err := d.Start(t.Context(), cfg)
		require.ErrorIs(t, err, ports.ErrAgentAccountSignedOut)
		require.Nil(t, conv)
		require.False(t, srv.sentMethod("thread/start") || srv.sentMethod("turn/start"))
	})
	srv.reply("account/read", login)
	srv.reply("thread/start", fmt.Sprintf(opened, quotedPath(cfg.WorkspacePath), "source", "null", ""))
	conv, err := d.Start(t.Context(), cfg)
	require.NoError(t, err)
	fingerprint, model := conv.(ports.ChatCheckpointIdentity).CheckpointIdentity()
	require.NotEmpty(t, fingerprint)
	require.NotContains(t, fingerprint, "@")
	require.NoError(t, conv.Close())
	cfg.ExpectedCheckpointLogin = "" // A device fork relies on the committed identity.
	cfg.WorkspacePath = t.TempDir()
	cfg.SystemPrompt = "current instructions"
	cfg.Source = &domain.ConversationSource{
		HistoryDigest:       domain.ExtendCheckpointHistory("", "remember saffron", domain.CheckpointDigest("saffron")),
		TurnCount:           1,
		ConversationBinding: domain.ConversationBinding{ProviderConversationID: "source", Identity: fingerprint, Model: model},
		ProviderTurnID:      "turn-1",
	}
	fork := fmt.Sprintf(opened, quotedPath(cfg.WorkspacePath), "child", `"source"`, turn)
	withoutAnswer := func(s string) string {
		return strings.ReplaceAll(s, `,{"type":"agentMessage","id":"msg_1","text":"saffron"}`, "")
	}
	earlier := strings.NewReplacer("turn-1", "turn-0", "saffron", "pepper", "msg_1", "msg_0")
	first := earlier.Replace(turn)
	for _, tc := range []struct{ name, earlier string }{
		{"exact earlier exchange", first},
		{"both omit first answer", earlier.Replace(withoutAnswer(turn))},
		{"both alter first answer", strings.ReplaceAll(first, `"text":"pepper"`, `"text":"salt"`)},
		{"both alter first prompt", strings.ReplaceAll(first, "remember pepper", "remember salt")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, srv := newTestDriver(t)
			srv.reply("account/read", login)
			history := tc.earlier + "," + turn
			srv.reply("thread/read", strings.Replace(read, turn, history, 1))
			srv.reply("thread/fork", strings.Replace(fork, turn, history, 1))
			source := *cfg.Source
			source.TurnCount = 2
			prefix := domain.ExtendCheckpointHistory("", "remember pepper", domain.CheckpointDigest("pepper"))
			source.HistoryDigest = domain.ExtendCheckpointHistory(prefix, "remember saffron", domain.CheckpointDigest("saffron"))
			next := cfg
			next.Source = &source
			child, err := d.ForkIntoHost(t.Context(), "source", "turn-1", next)
			if tc.earlier == first {
				require.NoError(t, err)
				require.NoError(t, child.Close())
				return
			}
			require.ErrorIs(t, err, domain.ErrCheckpointMissing)
			require.Nil(t, child)
			require.False(t, srv.sentMethod("thread/fork"))
		})
	}
	for _, tc := range []struct{ name, account, history, child string }{
		{"both omit answer", login, withoutAnswer(read), withoutAnswer(fork)},
		{"both altered prompt", login, strings.ReplaceAll(read, "remember saffron", "remember pepper"), strings.ReplaceAll(fork, "remember saffron", "remember pepper")},
		{"both altered answer", login, strings.ReplaceAll(read, `msg_1","text":"saffron`, `msg_1","text":"pepper`), strings.ReplaceAll(fork, `msg_1","text":"saffron`, `msg_1","text":"pepper`)},
		{"exact", login, read, fork},
		{"login changed", strings.ReplaceAll(login, "work@", "other@"), read, fork},
		{"missing source", login, "", fork},
		{"pending permission", login, strings.ReplaceAll(read, `"notLoaded"`, `"active","activeFlags":["waitingOnApproval"]`), fork},
		{"incomplete", login, strings.ReplaceAll(read, "completed", "inProgress"), fork},
		{"summary", login, strings.ReplaceAll(read, "full", "summary"), fork},
		{"wrong anchor", login, strings.ReplaceAll(read, "turn-1", "later"), fork},
		{"truncated", login, read, strings.ReplaceAll(fork, "saffron", "")},
		{"same thread", login, read, strings.ReplaceAll(fork, "child", "source")},
		{"provider changed", login, read, strings.ReplaceAll(fork, "openai", "other")},
		{"wrong model", login, read, strings.ReplaceAll(fork, "gpt-test", "other")},
		{"interactive", login, read, strings.ReplaceAll(fork, "never", "on-request")},
		{"old override", login, read, strings.ReplaceAll(fork, `"approvalsReviewer":"user"`, `"approvalsReviewer":"auto_review"`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, srv := newTestDriver(t)
			srv.reply("account/read", tc.account)
			if tc.history == "" {
				srv.replyError("thread/read", -32600, "thread missing")
			} else {
				srv.reply("thread/read", tc.history)
			}
			srv.reply("thread/fork", tc.child)
			child, err := d.ForkIntoHost(t.Context(), "source", "turn-1", cfg)
			require.False(t, srv.sentMethod("thread/start") || srv.sentMethod("thread/resume") || srv.sentMethod("turn/start"))
			if tc.name != "exact" {
				require.Error(t, err)
				require.Nil(t, child)
				if tc.account != login {
					require.False(t, srv.sentMethod("thread/read"))
				}
				if tc.history != read || tc.account != login {
					require.False(t, srv.sentMethod("thread/fork"))
				}
				return
			}
			require.NoError(t, err)
			defer child.Close()
			var params map[string]any
			require.NoError(t, json.Unmarshal(srv.awaitFrame(func(f frame) bool { return f.Method == "thread/fork" }).Params, &params))
			require.Equal(t, "turn-1", params["lastTurnId"])
			require.Equal(t, "source", params["threadId"])
			require.Equal(t, cfg.WorkspacePath, params["cwd"])
			require.Equal(t, "current instructions", params["developerInstructions"])
			require.Equal(t, "never", params["approvalPolicy"])
			require.Equal(t, "danger-full-access", params["sandbox"])
			require.Equal(t, "user", params["approvalsReviewer"])
			require.NotContains(t, params, "excludeTurns")
			require.Equal(t, "child", child.ProviderConversationID())
		})
	}
}

func quotedPath(path string) string { b, _ := json.Marshal(path); return string(b) }

func TestConversationCheckpointCompaction(t *testing.T) {
	const login = `{"account":{"type":"chatgpt","email":"work@example.test","planType":"plus"}}`
	const work = `{"id":"work","items":[{"type":"userMessage","id":"1","content":[{"type":"text","text":"task"}]},{"type":"agentMessage","id":"2","text":"answer"}],"status":"completed","itemsView":"full"}`
	const compact = `{"id":"compact","items":[{"type":"contextCompaction","id":"item"}],"status":"completed","itemsView":"full"}`
	const history = work + "," + compact
	const read = `{"thread":{"id":"source","status":{"type":"idle"},"turns":[` + history + `]}}`
	const opened = `{"modelProvider":"openai","model":"gpt-test","cwd":%s,"approvalPolicy":"never","approvalsReviewer":"user","sandbox":{"type":"dangerFullAccess"},"thread":{"id":"child","status":{"type":"idle"},"forkedFromId":"source","turns":[` + history + `]}}`
	source := domain.ConversationSource{
		ConversationBinding: domain.ConversationBinding{ProviderConversationID: "source", Identity: domain.CheckpointLoginFingerprint("work@example.test"), Model: "gpt-test"},
		TurnCount:           1, ProviderTurnID: "codex:3:xyzwork", HistoryDigest: domain.ExtendCheckpointHistory("", "task", domain.CheckpointDigest("answer")),
	}
	secret := strings.NewReplacer("thread-1", "source", "turn-1", "compact", `"header":`, `"isSecret":true,"header":`).Replace(inputParams)
	for _, tc := range []struct {
		name, method, params string
		want                 error
	}{
		{"live elicitation", "mcpServer/elicitation/request", `{"mode":"form","message":"Confirm","requestedSchema":{"type":"object"}}`, domain.ErrCheckpointMissing},
		{"live secret question", "item/tool/requestUserInput", secret, domain.ErrCheckpointMissing},
		{"child secret question", "item/tool/requestUserInput", strings.Replace(secret, "source", "child", 1), nil},
		{"live rerouted back", "", "", domain.ErrCheckpointRerouted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, srv := newTestDriver(t)
			srv.reply("account/read", login)
			srv.reply("thread/read", read)
			c, err := d.connect(t.Context(), t.TempDir(), nil, "")
			require.NoError(t, err)
			defer c.Close()
			c.start("source", source.Model, "low")
			if tc.method != "" {
				srv.push(fmt.Sprintf(`{"id":99,"method":%q,"params":%s}`, tc.method, tc.params))
				refused := srv.awaitFrame(func(f frame) bool { return f.ID != nil && string(*f.ID) == "99" })
				require.NotNil(t, refused.Error)
			} else {
				srv.push(`{"method":"model/rerouted","params":{"threadId":"source","turnId":"compact","fromModel":"gpt-test","toModel":"other"}}`)
				srv.push(`{"method":"model/rerouted","params":{"threadId":"source","turnId":"compact","fromModel":"other","toModel":"gpt-test"}}`)
			}
			id, err := c.VerifyCompaction(t.Context(), source)
			require.ErrorIs(t, err, tc.want)
			if tc.want != nil {
				require.Empty(t, id)
			} else {
				require.Equal(t, "compact", id)
			}
		})
	}
	for _, method := range []string{"item/commandExecution/requestApproval", "item/tool/requestUserInput"} {
		t.Run("replayed "+method, func(t *testing.T) {
			d, srv := newTestDriver(t)
			srv.replyError("initialize", -32600, "Already initialized")
			srv.reply("account/read", login)
			srv.reply("thread/read", read)
			proc, err := d.spawn(t.Context(), "", t.TempDir(), nil)
			require.NoError(t, err)
			defer proc.stdin.Close()
			proc.reconnected = true
			c := d.compactionProbe(proc, source)
			srv.push(fmt.Sprintf(`{"id":99,"method":%q,"params":{"threadId":"source","turnId":"compact"}}`, method))
			refused := srv.awaitFrame(func(f frame) bool { return f.ID != nil && string(*f.ID) == "99" })
			require.NotNil(t, refused.Error)
			id, err := c.recoverCompaction(t.Context(), source)
			require.ErrorIs(t, err, domain.ErrCheckpointMissing)
			require.Empty(t, id)
		})
	}
	for _, tc := range []struct {
		name, response        string
		rerouted, interaction bool
		want                  error
	}{
		{"detached exact", read, false, false, nil},
		{"detached altered history", strings.Replace(read, "answer", "altered", 1), false, false, domain.ErrCheckpointMissing},
		{"detached partial history", strings.Replace(read, ","+compact, "", 1), false, false, ports.ErrChatHistoryUnsettled},
		{"detached prior reroute", read, true, false, domain.ErrCheckpointRerouted},
		{"detached prior interaction", read, false, true, domain.ErrCheckpointMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, srv := newTestDriver(t)
			srv.replyError("initialize", -32600, "Already initialized")
			srv.reply("account/read", login)
			srv.reply("thread/read", tc.response)
			proc, err := d.spawn(t.Context(), "", t.TempDir(), nil)
			require.NoError(t, err)
			defer proc.stdin.Close()
			d.persistent = true
			d.connectHost = func(_ context.Context, cfg persistenthost.Config) (*persistenthost.Transport, error) {
				require.True(t, cfg.ReconnectOnly)
				require.Equal(t, "original", cfg.SessionID)
				return &persistenthost.Transport{
					Stdin: struct {
						io.Writer
						io.Closer
					}{proc.stdin, srv.toClient}, Stdout: proc.stdout, Reconnected: true,
					CodexDefaults: &persistenthost.CodexDefaults{ThreadID: "source", Model: "gpt-test", Rerouted: tc.rerouted, InteractionRequested: tc.interaction},
				}, nil
			}
			id, err := d.RecoverCompaction(t.Context(), "original", t.TempDir(), t.TempDir(), source)
			require.ErrorIs(t, err, tc.want)
			if tc.want == nil {
				require.Equal(t, "compact", id)
			} else {
				require.Empty(t, id)
			}
			require.False(t, srv.sentMethod("turn/start") || srv.sentMethod("thread/resume") || srv.sentMethod("thread/compact/start"))
		})
	}
	for _, tc := range []struct {
		name, thread     string
		handshakeFailure bool
		want             error
	}{
		{"other thread", "child", false, nil},
		{"candidate rerouted", "source", false, domain.ErrCheckpointRerouted},
		{"reroute before handshake failure", "source", true, domain.ErrCheckpointRerouted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, srv := newTestDriver(t)
			srv.reply("account/read", login)
			srv.reply("thread/read", read)
			if tc.handshakeFailure {
				srv.replyError("initialize", -32600, "unavailable")
			} else {
				srv.replyError("initialize", -32600, "Already initialized")
			}
			proc, err := d.spawn(t.Context(), "", t.TempDir(), nil)
			require.NoError(t, err)
			defer proc.stdin.Close()
			proc.reconnected = true
			c := d.compactionProbe(proc, source)
			srv.push(`{"method":"turn/started","params":{}}`)
			srv.push(fmt.Sprintf(`{"method":"model/rerouted","params":{"threadId":%q,"turnId":"compact","fromModel":"gpt-test","toModel":"other"}}`, tc.thread))
			srv.push(`{"method":"turn/completed","params":{}}`)
			id, err := c.recoverCompaction(t.Context(), source)
			require.ErrorIs(t, err, tc.want)
			if tc.want != nil {
				require.Empty(t, id)
			} else {
				require.Equal(t, "compact", id)
			}
			select {
			case _, open := <-c.conn.notifs():
				require.False(t, open, "recovery left unread replay frames")
			case <-time.After(time.Second):
				t.Fatal("notification relay did not exit")
			}
		})
	}
	for _, tc := range []struct{ name, response string }{
		{"exact", read},
		{"missing marker", strings.Replace(read, ","+compact, "", 1)},
		{"different worker", strings.Replace(read, `"work"`, `"other"`, 1)},
		{"wrong answer", strings.Replace(read, "answer", "other", 1)},
		{"in flight", strings.Replace(read, compact, strings.Replace(compact, "completed", "inProgress", 1), 1)},
		{"approval", strings.Replace(read, `"idle"`, `"active","activeFlags":["waitingOnApproval"]`, 1)},
		{"wrong login", read},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, srv := newTestDriver(t)
			if tc.name == "wrong login" {
				srv.reply("account/read", strings.Replace(login, "work@", "other@", 1))
			} else {
				srv.reply("account/read", login)
			}
			srv.reply("thread/read", tc.response)
			c, err := d.connect(t.Context(), t.TempDir(), nil, "")
			require.NoError(t, err)
			defer c.Close()
			id, err := c.VerifyCompaction(t.Context(), source)
			require.False(t, srv.sentMethod("turn/start") || srv.sentMethod("thread/resume") || srv.sentMethod("thread/compact/start"))
			if tc.name != "exact" {
				require.Error(t, err)
				require.Empty(t, id)
				if tc.name == "wrong login" {
					require.False(t, srv.sentMethod("thread/read"))
				}
				return
			}
			require.NoError(t, err)
			require.Equal(t, "compact", id)
		})
	}
	for _, altered := range []bool{false, true} {
		d, srv := newTestDriver(t)
		cfg := ports.ChatStartConfig{WorkspacePath: t.TempDir(), VerifyCheckpoint: true, CheckLaunchApproval: true, Model: "gpt-test", Permissions: domain.PermissionModeDefault}
		saved := source
		saved.TurnCount++
		saved.ProviderTurnID = "compact"
		saved.HistoryDigest = domain.ExtendCheckpointCompaction(saved.HistoryDigest, "compact")
		cfg.Source = &saved
		srv.reply("account/read", login)
		response := read
		if altered {
			response = strings.Replace(read, "answer", "other", 1)
		}
		srv.reply("thread/read", response)
		srv.reply("thread/fork", fmt.Sprintf(opened, quotedPath(cfg.WorkspacePath)))
		child, err := d.ForkIntoHost(t.Context(), "source", "compact", cfg)
		if altered {
			require.ErrorIs(t, err, domain.ErrCheckpointMissing)
			require.False(t, srv.sentMethod("thread/fork"))
		} else {
			require.NoError(t, err)
			require.NoError(t, child.Close())
		}
	}
}
