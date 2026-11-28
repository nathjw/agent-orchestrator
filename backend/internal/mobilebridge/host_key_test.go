package mobilebridge

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestTheHostKeyIsMadeOnceAndKeptPrivate(t *testing.T) {
	statePath := Path(t.TempDir())
	first, err := HostKey(statePath)
	if err != nil {
		t.Fatal(err)
	}
	again, err := HostKey(statePath)
	if err != nil || !first.Equal(again) {
		t.Fatalf("a second read made another key: %v", err)
	}
	info, err := os.Stat(filepath.Join(filepath.Dir(statePath), "host.key"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("host.key mode = %v", info.Mode().Perm())
	}
}

func TestADamagedHostKeyIsReplacedAndKeptAside(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "config.json")
	keyPath := filepath.Join(filepath.Dir(statePath), "host.key")
	if err := os.WriteFile(keyPath, []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := HostKey(statePath); err != nil {
		t.Fatal(err)
	}
	if seed, err := os.ReadFile(keyPath); err != nil || len(seed) != ed25519.SeedSize {
		t.Fatalf("host.key = %d bytes (%v)", len(seed), err)
	}
	if bad, err := os.ReadFile(keyPath + ".bad"); err != nil || string(bad) != "short" {
		t.Fatalf("host.key.bad = %q (%v)", bad, err)
	}
}
