package opencodev2

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestDataHomeIsSiblingOfUserDataHome(t *testing.T) {
	parent := t.TempDir()
	t.Setenv("XDG_DATA_HOME", parent)
	got, err := DataHome(context.Background())
	if err != nil || got != filepath.Join(parent, "opencode-v2-home") {
		t.Fatalf("DataHome = (%q, %v)", got, err)
	}
	t.Setenv("XDG_DATA_HOME", got)
	if again, _ := DataHome(context.Background()); again != got {
		t.Fatalf("DataHome is not idempotent: %q != %q", again, got)
	}
}

func TestDataHomeRejectsRelativeXDGDataHome(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "relative/data")
	if _, err := DataHome(context.Background()); err == nil || !strings.Contains(err.Error(), "must be absolute") {
		t.Fatalf("DataHome error = %v, want absolute-path rejection", err)
	}
}

func TestDataHomeIgnoresOtherStores(t *testing.T) {
	parent := t.TempDir()
	t.Setenv("XDG_DATA_HOME", parent)
	if err := os.Mkdir(filepath.Join(parent, "opencode"), 0700); err != nil {
		t.Fatal(err)
	}
	home, err := DataHome(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "opencode")); !os.IsNotExist(err) {
		t.Fatalf("unexpected store copy: %v", err)
	}
}

func TestLaunchCommandIsolatesDataHome(t *testing.T) {
	parent := t.TempDir()
	t.Setenv("XDG_DATA_HOME", parent)
	t.Setenv("OPENCODE_CONFIG_CONTENT", "")
	argv, err := command(context.Background(), "/bin/opencode", ports.LaunchConfig{SessionID: "s1"}, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"env", "XDG_DATA_HOME=" + filepath.Join(parent, "opencode-v2-home"), "/bin/opencode", "--standalone"}
	if len(argv) != len(want) {
		t.Fatalf("argv = %#v, want %#v", argv, want)
	}
	for i := range want {
		if argv[i] != want[i] {
			t.Fatalf("argv = %#v, want %#v", argv, want)
		}
	}
}
