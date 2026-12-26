package authprobe

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestCLIStatusDiagnosticsPreserveFailureWithoutRawOutput(t *testing.T) {
	for _, tc := range []struct {
		name, output, code string
		err                error
		wait               bool
	}{
		{name: "timeout", code: "probe_timeout", wait: true},
		{name: "command failed", output: "secret-token", code: "command_failed", err: errors.New("secret-token")},
		{name: "unreadable output", output: "secret-token", code: "output_unrecognized"},
		{name: "signed out", output: "not logged in secret-token", code: "cli_signed_out"},
		{name: "signed in", output: "logged in secret-token", code: "cli_signed_in"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := CmdRunner
			t.Cleanup(func() { CmdRunner = old })
			CmdRunner = func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
				if tc.wait {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return []byte(tc.output), tc.err
			}
			// Only the mock waiting on ctx.Done should advance the probe deadline.
			synctest.Test(t, func(t *testing.T) {
				status, steps, err := CLIStatusWithDiagnostics(context.Background(), "/bin/mock", [][]string{{"status"}}, time.Millisecond, nil)
				if err != nil {
					t.Fatal(err)
				}
				if len(steps) != 1 || steps[0].Code != tc.code || steps[0].Method != "mock status" {
					t.Fatalf("expected one mock status diagnostic with code %s", tc.code)
				}
				if tc.code == "probe_timeout" && status != ports.AgentAuthStatusUnknown {
					t.Fatalf("status: %s", status)
				}
				payload, _ := json.Marshal(steps)
				if strings.Contains(string(payload), "secret-token") {
					t.Fatal("raw output leaked into diagnostics")
				}
			})
		})
	}
}
