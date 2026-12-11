package deepseekharness

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPolicyIntegrationClassification(t *testing.T) {
	for _, tc := range []struct {
		name, raw      string
		stale, wantErr bool
	}{
		{"missing", "", true, true},
		{"current", `{"mode":"workspace-write","integration":"` + PolicyIntegrationVersion() + `"}`, false, false},
		{"legacy lacks native instructions", `{"mode":"workspace-write"}`, true, true},
		{"stale version", `{"mode":"workspace-write","integration":"old"}`, true, true},
		{"malformed", `{`, false, true},
		{"other missing state", `{"something":"else"}`, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := policySelectionPath(dir, "task", "scope")
			if tc.raw != "" {
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(tc.raw), 0600); err != nil {
					t.Fatal(err)
				}
			}
			err := UpdatePolicySelection(t.Context(), dir, "task", "scope", "danger-full-access")
			if (err != nil) != tc.wantErr || errors.Is(err, ErrStartupIntegrationUnavailable) != tc.stale {
				t.Fatalf("classification: %v", err)
			}
			if tc.name == "missing" {
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("fabricated missing policy for old process")
				}
			}
		})
	}
}
