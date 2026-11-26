package codexappserver

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestCLIMailboxPreservesSandboxRootsOnStartAndResume(t *testing.T) {
	for _, resume := range []bool{false, true} {
		for _, readOnly := range []bool{false, true} {
			d, srv := newTestDriver(t)
			srv.respondTo("config/read", `{"config":{"sandbox_workspace_write":{"writable_roots":["/user/grant"]}}}`)
			root := filepath.Join(t.TempDir(), "0123456789abcdef0123456789abcdef")
			env := map[string]string{agentcli.EnvMailbox: root, agentcli.EnvSigningSeed: "test-only", agentcli.EnvIdentity: "0123456789abcdef0123456789abcdef"}
			var conv ports.ChatConversation
			var err error
			method := "thread/start"
			if resume {
				method = "thread/resume"
				conv, err = d.Resume(t.Context(), ports.ChatResumeConfig{SessionID: "ao-cli", WorkspacePath: t.TempDir(), ProviderConversationID: "thread-1", Env: env, ReadOnly: readOnly, AdditionalDirectories: []string{"/task/grant"}})
			} else {
				conv, err = d.Start(t.Context(), ports.ChatStartConfig{SessionID: "ao-cli", WorkspacePath: t.TempDir(), Env: env, ReadOnly: readOnly, AdditionalDirectories: []string{"/task/grant"}})
			}
			if err != nil {
				t.Fatal(err)
			}
			f := srv.awaitFrame(func(f frame) bool { return f.Method == method })
			var params struct {
				Config map[string]json.RawMessage `json:"config"`
			}
			if err := json.Unmarshal(f.Params, &params); err != nil {
				t.Fatal(err)
			}
			var roots []string
			if raw := params.Config["sandbox_workspace_write.writable_roots"]; raw != nil {
				if err := json.Unmarshal(raw, &roots); err != nil {
					t.Fatal(err)
				}
			}
			if readOnly && len(roots) > 0 || !readOnly && (!slices.Contains(roots, root) || !slices.Contains(roots, "/user/grant") || !slices.Contains(roots, "/task/grant")) {
				t.Fatalf("%s readOnly=%v roots=%v", method, readOnly, roots)
			}
			_ = conv.Close()
		}
	}
}
