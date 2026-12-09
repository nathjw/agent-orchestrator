package deepseekharnessacp

import (
	"os"
	"strings"
	"testing"

	acpdriver "github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/acp"
)

func TestLocalArtifactScopeIsNotGrantedToReadOnlyReviewer(t *testing.T) {
	for _, readOnly := range []bool{false, true} {
		args, _, err := configure(t.Context(), acpdriver.LaunchConfig{DataDir: t.TempDir(), SessionID: "session-1", ReadOnly: readOnly})
		if err != nil {
			t.Fatal(err)
		}
		want := 4
		if readOnly {
			want = 6
		}
		raw, err := os.ReadFile(args[len(args)-1])
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "additionalWritableRoots") == readOnly {
			t.Fatalf("incorrect artifact grant: %s", raw)
		}
		if len(args) != want {
			t.Fatalf("readOnly=%v args=%v", readOnly, args)
		}
	}
}
