//go:build !windows

package e2e

import (
	"os"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/testenv"
)

func TestMain(m *testing.M) {
	testenv.ClearSession()
	os.Exit(m.Run())
}
