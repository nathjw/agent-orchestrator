package deepseekharness

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Explicitly opt in to one real no-tool inference through the actual AO
// Terminal adapter. Existing DSH profiles/defaults remain untouched.
func TestLiveHeadlessSelectedModelAndEffort(t *testing.T) {
	model := os.Getenv("AO_LIVE_DEEPSEEK_MODEL")
	if model == "" {
		t.Skip("set AO_LIVE_DEEPSEEK_MODEL to an advertised route to send a real prompt")
	}
	effort := os.Getenv("AO_LIVE_DEEPSEEK_EFFORT")
	if effort == "" {
		t.Fatal("AO_LIVE_DEEPSEEK_EFFORT must name a published choice")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd, err := New().headlessLaunchCommand(ctx, ports.LaunchConfig{
		DataDir: t.TempDir(), SessionID: "live-terminal-selection",
		Config: ports.AgentConfig{Model: model, Effort: effort},
		Prompt: "Do not call tools. Reply with exactly AO_DSH_SELECTED_ROUTE_OK.",
	})
	if err != nil {
		t.Fatal(err)
	}
	process := exec.CommandContext(ctx, cmd[0], cmd[1:]...)
	process.Dir = t.TempDir()
	process.Env = append(os.Environ(), "DSH_TELEMETRY_DISABLED=1")
	output, err := process.Output()
	if err != nil {
		t.Fatalf("selected DSH route failed: %v", err)
	}
	if !strings.Contains(string(output), "AO_DSH_SELECTED_ROUTE_OK") {
		t.Fatal("selected DSH route did not return the expected marker")
	}
}
