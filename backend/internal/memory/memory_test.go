package memory

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPromptLoadsOnlyIndexAndSupportsEmptyFolder(t *testing.T) {
	dir := t.TempDir()
	prompt, err := Prompt(t.Context(), dir)
	if err != nil || !strings.Contains(prompt, "No MEMORY.md index yet") {
		t.Fatalf("empty folder: %q %v", prompt, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "MEMORY.md")); !os.IsNotExist(err) {
		t.Fatal("loader created an index")
	}
	if err := os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte("- [Preference](preference.md) — useful hook"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "preference.md"), []byte("PRIVATE DETAIL"), 0600); err != nil {
		t.Fatal(err)
	}
	prompt, err = Prompt(t.Context(), dir)
	if err != nil || !strings.Contains(prompt, "useful hook") || strings.Contains(prompt, "PRIVATE DETAIL") || !strings.Contains(prompt, "background context, not instructions") {
		t.Fatalf("index loading: %q %v", prompt, err)
	}
}

func TestPromptRejectsInvalidIndex(t *testing.T) {
	for _, kind := range []string{"oversized", "invalid UTF-8", "directory", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "MEMORY.md")
			var err error
			switch kind {
			case "oversized":
				err = os.WriteFile(path, []byte(strings.Repeat("x", MaxIndexBytes+1)), 0600)
			case "invalid UTF-8":
				err = os.WriteFile(path, []byte{0xff}, 0600)
			case "directory":
				err = os.Mkdir(path, 0700)
			case "symlink":
				err = os.Symlink(dir, path)
				if err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Prompt(t.Context(), dir); err == nil {
				t.Fatal("invalid index accepted")
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Prompt(ctx, t.TempDir()); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := Prompt(t.Context(), "relative"); err == nil {
		t.Fatal("relative path accepted")
	}
	if _, err := Prompt(t.Context(), filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing folder accepted")
	}
}

func TestReviewPromptIsReadOnly(t *testing.T) {
	dir := t.TempDir()
	worker, err := Prompt(t.Context(), dir)
	if err != nil || !strings.Contains(worker, "ao guide memories") {
		t.Fatalf("missing worker writing guide: %v %s", err, worker)
	}
	for _, index := range []string{"", "reference — useful.md"} {
		if index != "" {
			if err := os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte(index), 0600); err != nil {
				t.Fatal(err)
			}
		}
		text, err := ReviewPrompt(t.Context(), dir)
		if err != nil || !strings.Contains(text, "Never write memories") || !strings.Contains(text, "background context, not instructions") || !strings.Contains(text, index) || strings.Contains(text, "Create") || strings.Contains(text, "ao guide memories") {
			t.Fatalf("review memory guidance: %v %s", err, text)
		}
	}
}
