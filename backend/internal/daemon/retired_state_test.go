package daemon

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPurgeRetiredStatePreservesCurrentCredentials(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "harnesses", "claude-code")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"oauth-token", "setup-token"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := purgeRetiredState(root); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "oauth-token")); !os.IsNotExist(err) {
		t.Fatalf("retired token survives: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "setup-token")); err != nil || string(data) != "setup-token" {
		t.Fatalf("current token changed: %q, %v", data, err)
	}
	if err := purgeRetiredState(t.TempDir()); err != nil {
		t.Fatalf("fresh data directory: %v", err)
	}
}

func TestPurgeRetiredStateRejectsEscapingParent(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(outside, "claude-code"), 0700); err != nil {
		t.Fatal(err)
	}
	token := filepath.Join(outside, "claude-code", "oauth-token")
	if err := os.WriteFile(token, []byte("external"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "harnesses")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := purgeRetiredState(root); err == nil {
		t.Fatal("accepted escaping state path")
	}
	if data, err := os.ReadFile(token); err != nil || string(data) != "external" {
		t.Fatalf("external credential changed: %q, %v", data, err)
	}
}
