package opencodev2

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestManagedV2IdleResumeReportsViewedIdentityWithoutInventingTurn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node fixture unavailable")
	}
	root := t.TempDir()
	module := filepath.Join(root, "plugin.mjs")
	capture := filepath.Join(root, "capture.jsonl")
	writeV2TestFile(t, module, v2PluginSource, 0600)
	writeV2TestFile(t, filepath.Join(root, "ao"), `#!/usr/bin/env node
let input='';process.stdin.on('data',c=>input+=c);process.stdin.on('end',()=>require('node:fs').appendFileSync(process.env.AO_TEST_CAPTURE,JSON.stringify({args:process.argv.slice(2),input})+'\n'));
`, 0700)
	harness := writeV2Harness(t, root)
	cmd := exec.CommandContext(context.Background(), node, harness, module, root, "resume")
	cmd.Env = append(os.Environ(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"), "AO_TEST_CAPTURE="+capture, "AO_RUNTIME_LAUNCH_ID=resume-launch")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	calls := readV2HookCalls(t, capture)
	if len(calls) != 3 || calls[0].Args[2] != "ready" || calls[1].Args[2] != "session-start" || calls[2].Args[2] != "ready" {
		t.Fatal(calls)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(calls[0].Input), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["session_id"] != nil || payload["ao_coordination_protocol"] != float64(1) {
		t.Fatal("launch handshake fabricated a native conversation", payload)
	}
	if err := json.Unmarshal([]byte(calls[1].Input), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["session_id"] != "ao-harness:opencode-v2:ses_native_v2" || payload["launch_id"] != "resume-launch" {
		t.Fatal(payload)
	}
}
