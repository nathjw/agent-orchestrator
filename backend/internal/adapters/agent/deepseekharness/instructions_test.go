package deepseekharness

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func readInstructionsPatch(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var patch []struct {
		Insert []struct {
			Config struct {
				PromptFile string `json:"promptFile"`
			} `json:"config"`
		} `json:"insert"`
	}
	if err := json.Unmarshal(raw, &patch); err != nil {
		t.Fatal(err)
	}
	if len(patch) == 0 || len(patch[0].Insert) != 1 {
		t.Fatal("instructions plugin missing")
	}
	file := patch[0].Insert[0].Config.PromptFile
	text, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		for _, p := range []string{file, path} {
			info, e := os.Stat(p)
			if e != nil || info.Mode().Perm() != 0600 {
				t.Fatalf("not private: %s %v", p, e)
			}
		}
	}
	return string(text)
}

func TestInstructionsKeepLiteralTextPrivateAndIsolated(t *testing.T) {
	dir := t.TempDir()
	text := "AO rules: {{literal}}\nUnicode: 日本語\n"
	first, err := InstructionsSettingsArgs(t.Context(), dir, "task", "scope", text)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(first, " "), text) || readInstructionsPatch(t, first[1]) != text {
		t.Fatal("instruction transport changed text")
	}
	for _, cfg := range [][3]string{{"other", "scope", text}, {"task", "other", text}, {"task", "scope", "changed"}} {
		next, e := InstructionsSettingsArgs(t.Context(), dir, cfg[0], cfg[1], cfg[2])
		if e != nil {
			t.Fatal(e)
		}
		if next[1] == first[1] || readInstructionsPatch(t, first[1]) != text || readInstructionsPatch(t, next[1]) != cfg[2] {
			t.Fatal("launch overwrote another instruction snapshot")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := InstructionsSettingsArgs(ctx, dir, "task", "scope", text); err == nil {
		t.Fatal("ignored cancellation")
	}
	if _, err := InstructionsSettingsArgs(t.Context(), "relative", "task", "scope", text); err == nil {
		t.Fatal("accepted relative data dir")
	}
}

func TestInstructionsPlugin(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node required")
	}
	cmd := exec.CommandContext(t.Context(), node, "--test", "instructions_test.mjs")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("instructions plugin: %v\n%s", err, out)
	}
}

func TestInstructionsMissingFilePreventsStartup(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node required")
	}
	file, _ := filepath.Abs("instructions.mjs")
	cmd := exec.CommandContext(t.Context(), node, "--input-type=module", "-e", `import {pathToFileURL} from 'node:url'; const {apply}=await import(pathToFileURL(process.argv[1])); let ready=false; try {apply({systemPrompt:{section(){}},on(){},provide(){ready=true}}, {promptFile:process.argv[2]});process.exit(1)} catch {if(ready)process.exit(2)}`, file, filepath.Join(t.TempDir(), "missing"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("startup failure: %v %s", err, out)
	}
}
