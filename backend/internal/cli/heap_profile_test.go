package cli

import (
	"strings"
	"testing"
)

func TestHeapProfileCommands(t *testing.T) {
	for _, tc := range []struct{ method, action string }{
		{"POST", "start"}, {"GET", "status"}, {"DELETE", "stop"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			cfg := setConfigEnv(t)
			srv, got := reviewServer(t, 200, `{"state":"running","source":"cli","interval":"1m0s","samples":1,"latest":"baseline.pprof"}`)
			writeRunFileFor(t, cfg, srv)
			out, _, err := executeCLI(t, aliveDeps(), "heap-profile", tc.action, "--json")
			if err != nil || got.method != tc.method || got.path != "/api/v1/dev/heap-profile" || !strings.Contains(out, `"latest": "baseline.pprof"`) {
				t.Fatal(out, err, got)
			}
		})
	}
	for _, args := range [][]string{{"heap-profile"}, {"heap-profile", "unknown"}, {"heap-profile", "start", "/tmp/other"}} {
		if _, _, err := executeCLI(t, Deps{}, args...); ExitCode(err) != 2 {
			t.Fatal(args, err)
		}
	}
}
