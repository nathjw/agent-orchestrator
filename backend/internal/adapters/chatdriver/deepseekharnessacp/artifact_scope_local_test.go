//go:build ao_local

package deepseekharnessacp

import (
	acpdriver "github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/acp"
	"testing"
)

func TestLocalArtifactScopeIsNotGrantedToReadOnlyReviewer(t *testing.T) {
	for _, readOnly := range []bool{false, true} {
		args, _, err := configure(t.Context(), acpdriver.LaunchConfig{DataDir: t.TempDir(), SessionID: "session-1", ReadOnly: readOnly})
		if err != nil {
			t.Fatal(err)
		}
		want := 4
		if readOnly {
			want = 2
		}
		if len(args) != want {
			t.Fatalf("readOnly=%v args=%v", readOnly, args)
		}
	}
}
