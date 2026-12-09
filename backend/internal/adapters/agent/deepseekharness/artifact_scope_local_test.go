package deepseekharness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalArtifactScopeIsSessionOwnedAndDoesNotDisableSandbox(t *testing.T) {
	data := t.TempDir()
	args, err := PolicySettingsArgs(t.Context(), data, "standalone-8", "", "", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(args) != 2 || args[0] != "--patch" {
		t.Fatalf("args=%v", args)
	}
	body, err := os.ReadFile(args[1])
	if err != nil {
		t.Fatal(err)
	}
	var patches []struct {
		Insert []struct {
			ID     string `json:"id"`
			Config struct {
				Roots []string `json:"additionalWritableRoots"`
			} `json:"config"`
		} `json:"insert"`
	}
	if err := json.Unmarshal(body, &patches); err != nil {
		t.Fatal(err)
	}
	entries := patches[0].Insert
	if len(entries) != 1 || entries[0].ID != "ao-worker-policy" || len(entries[0].Config.Roots) != 1 || entries[0].Config.Roots[0] != filepath.Join(data, "artifacts", "standalone-8") {
		t.Fatalf("scope=%s", body)
	}
	if info, err := os.Stat(entries[0].Config.Roots[0]); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("artifact root: info=%v err=%v", info, err)
	}
	for _, id := range []string{"..", "../other", "a/b", `a\b`} {
		if _, err := PolicySettingsArgs(t.Context(), data, id, "", "", true); err == nil {
			t.Errorf("accepted escaping session %q", id)
		}
	}
}

func TestCLIScopeAddsOnlyTheMailboxToArtifactGrant(t *testing.T) {
	data := t.TempDir()
	mailbox := filepath.Join(data, "agent-cli", "mailboxes", "0123456789abcdef0123456789abcdef")
	args, err := PolicySettingsArgs(t.Context(), data, "lead", "", "workspace-write", true, mailbox)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(args[1])
	if err != nil {
		t.Fatal(err)
	}
	var patches []struct {
		Insert []struct {
			ID     string `json:"id"`
			Config struct {
				Roots []string `json:"additionalWritableRoots"`
			} `json:"config"`
		} `json:"insert"`
	}
	if err := json.Unmarshal(raw, &patches); err != nil {
		t.Fatal(err)
	}
	entries := patches[0].Insert
	if len(entries) != 1 || entries[0].ID != "ao-worker-policy" || len(entries[0].Config.Roots) != 2 || entries[0].Config.Roots[1] != mailbox {
		t.Fatal("unexpected DSH sandbox grant", string(raw), err)
	}
}
