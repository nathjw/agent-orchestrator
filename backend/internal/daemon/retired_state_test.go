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

func TestPurgeRetiredCredentialsAndTelemetryFiles(t *testing.T) {
	root := t.TempDir()
	retired := []string{
		"handoffs/session-1/switch-1/final.json",
		"github-pat.json", "cloud-auth.bin", "cloud-session.json", "cloud-agent-browser.key",
		"share-links.json", "session-share-links.bin", "mobile/host.key",
		"mobile/host.key.bad", "mobile/named-tunnel.json", "telemetry_opt_out",
		"telemetry_install_id", "telemetry_anonymous_id", "telemetry_installed_emitted",
		"telemetry_bound_user", "telemetry_experiment_cohort", "telemetry_cli_detected_emitted",
		"telemetry_first_session_spawned", "telemetry_first_project_created",
		"reviewer-runtime/reviewer-1/config/settings.json", "reviewer-runtime/reviewer-1/manifests/task.json",
		"reviewer-runtime/reviewer-2/workspace/old.txt",
	}
	kept := []string{
		"mobile/config.json", "mobile/access-devices.json", "mobile/identity.json",
		"harnesses/claude-code/setup-token", "usage/events.json", "projects/source.txt",
		"artifacts/session/report.md", "telemetry-notes.md", "reviewer-runtime/bin/ao",
	}
	for _, paths := range [][]string{retired, kept} {
		for _, name := range paths {
			path := filepath.Join(root, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(name), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for range 2 {
		if err := purgeRetiredState(root); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range retired {
		if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(name))); !os.IsNotExist(err) {
			t.Errorf("retired %s remains: %v", name, err)
		}
	}
	for _, name := range kept {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil || string(data) != name {
			t.Errorf("retained %s changed: %q, %v", name, data, err)
		}
	}
}

func TestPurgeRetiredStateRemovesLinkWithoutDeletingTarget(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	target := filepath.Join(outside, "credential")
	if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "cloud-auth.bin")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := purgeRetiredState(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatalf("obsolete link survives: %v", err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "keep" {
		t.Fatalf("external target changed: %q, %v", data, err)
	}
}

func TestPurgeRetiredPricingCacheStaysWithinOwnedState(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	cache := filepath.Join(root, "pricing", "catalog", "v1")
	if err := os.MkdirAll(cache, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(outside, "keep")
	if err := os.WriteFile(target, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "manifest.json"), []byte("retired"), 0600); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(root, "pricing", "notes.txt")
	if err := os.WriteFile(kept, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(cache, "providers")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	for range 2 {
		if err := purgeRetiredState(root); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(cache); !os.IsNotExist(err) {
		t.Fatalf("retired cache remains: %v", err)
	}
	for path, want := range map[string]string{target: "outside", kept: "keep"} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatalf("retained file changed: %s: %q, %v", path, data, err)
		}
	}
}

func TestPurgeRetiredPricingCacheRejectsEscapingParent(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	target := filepath.Join(outside, "catalog", "v1")
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "keep"), []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "pricing")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := purgeRetiredState(root); err == nil {
		t.Fatal("accepted escaping pricing cache path")
	}
	if data, err := os.ReadFile(filepath.Join(target, "keep")); err != nil || string(data) != "outside" {
		t.Fatalf("external file changed: %q, %v", data, err)
	}
}

func TestPurgeRetiredReviewerDirectoryDoesNotFollowSymlink(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "keep"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "reviewer-runtime"), 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "reviewer-runtime", "old-reviewer")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := purgeRetiredState(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatalf("retired link remains: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(outside, "keep")); err != nil || string(data) != "keep" {
		t.Fatalf("symlink target changed: %q, %v", data, err)
	}
}
