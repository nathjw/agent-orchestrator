package claudecode

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
)

func TestCLIGrantDoesNotDisableOrBroadenBashSandbox(t *testing.T) {
	root := filepath.Join(t.TempDir(), "0123456789abcdef0123456789abcdef")
	env := map[string]string{agentcli.EnvMailbox: root, agentcli.EnvSigningSeed: "test-private-seed", agentcli.EnvIdentity: "0123456789abcdef0123456789abcdef", agentcli.EnvSocket: "/private/ao/api.sock"}
	raw, err := json.Marshal(CLISandboxSettings(env))
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"test-private-seed", "enabled", "allowAllUnixSockets", "excludedCommands", "allowUnsandboxedCommands", "allowedDomains", "networkAccess"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("CLI grant changed sandbox policy or exposed its secret: %s", raw)
		}
	}
	var grant struct {
		Filesystem struct{ AllowWrite []string } `json:"filesystem"`
	}
	if err := json.Unmarshal(raw, &grant); err != nil || len(grant.Filesystem.AllowWrite) != 1 || grant.Filesystem.AllowWrite[0] != root {
		t.Fatal("grant is not confined to the authenticated mailbox", string(raw), err)
	}
	if CLISandboxSettings(nil) != nil {
		t.Fatal("upstream launches received private grants")
	}
}
