package daemonupdate

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/process"
)

type bare struct {
	root, install string
	current       Offer
	fetch         fetchFunc
}

func readJSON(path string, v any) bool {
	data, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(data, v) == nil
}

// Detect requires both the running binary's build identity and positive
// ownership. In particular a local source deployment may use the same paths.
func Detect(ctx context.Context, c *Config, version, commit, dataDir, runFile string) {
	c.Mode = Pinned
	exe, err := os.Executable()
	if err != nil || runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return
	}
	detectAt(ctx, c, version, commit, dataDir, runFile, exe)
}

func detectAt(ctx context.Context, c *Config, version, commit, dataDir, runFile, exe string) {
	resources := filepath.Dir(filepath.Dir(exe))
	var build struct {
		FormatVersion                                           int
		Tag, Version, Target, SourceCommit, SchemaCompatibility string
	}
	if !readJSON(filepath.Join(resources, "BUILD_INFO.json"), &build) ||
		build.FormatVersion != 1 || !validTag(build.Tag) || build.Tag != "v"+version || build.Version != version ||
		build.Target != target || build.SourceCommit != commit ||
		!commitPattern.MatchString(commit) || !schemaPattern.MatchString(build.SchemaCompatibility) {
		return
	}
	c.Installed = Offer{Tag: build.Tag, Commit: commit, Schema: build.SchemaCompatibility}
	switch os.Getenv("AO_DAEMON_UPDATE_MODE") {
	case "", Bare:
	default:
		return
	}
	home, err := os.UserHomeDir()
	root := filepath.Join(home, ".ao", "local-host")
	expectedRun := filepath.Join(root, "running.json")
	const sandboxRoot = "/data/.config/harness/orchestrator"
	if dataDir == sandboxRoot+"/data" {
		root = sandboxRoot
		expectedRun = filepath.Join(home, ".ao", "running.json")
	}
	if err != nil || os.Getenv("INVOCATION_ID") == "" ||
		dataDir != filepath.Join(root, "data") || runFile != expectedRun {
		return
	}
	current, err := filepath.EvalSymlinks(filepath.Join(root, "current"))
	if err != nil || filepath.Dir(current) != filepath.Join(root, "releases") ||
		exe != filepath.Join(current, "resources", "daemon", "ao") {
		return
	}
	var receipt struct{ ManagedBy, Tag, SourceCommit, Compatibility, BundleSHA256, DaemonSHA256 string }
	if !readJSON(filepath.Join(resources, "local-install.json"), &receipt) ||
		receipt.ManagedBy != "release" || receipt.Tag != build.Tag || receipt.SourceCommit != commit ||
		receipt.Compatibility != build.SchemaCompatibility || !digestPattern.MatchString(receipt.BundleSHA256) ||
		!ownedByHostUnit(ctx) {
		return
	}
	f, err := os.Open(exe)
	if err != nil {
		return
	}
	defer f.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil || fmt.Sprintf("%x", hash.Sum(nil)) != receipt.DaemonSHA256 {
		return
	}
	c.Installed.SHA256 = receipt.BundleSHA256
	c.Mode = Bare
	c.Installer = &bare{root: root, install: filepath.Join(resources, "install"), current: c.Installed, fetch: github(os.Getenv("AO_DAEMON_RELEASE_ACCESS") == "public")}
}

// A foreground install can have the same files and inherit an invocation
// ID from an unrelated supervisor. Only the helper's unit can restart us.
func ownedByHostUnit(ctx context.Context) bool {
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := process.CommandContext(probe, "systemctl", "--user", "show", "ao-host.service",
		"-p", "MainPID", "-p", "InvocationID").Output()
	if err != nil {
		return false
	}
	var pid, invocation string
	for line := range strings.SplitSeq(string(out), "\n") {
		key, value, _ := strings.Cut(line, "=")
		switch key {
		case "MainPID":
			pid = value
		case "InvocationID":
			invocation = value
		}
	}
	return pid == fmt.Sprint(os.Getpid()) && invocation != "" && invocation == os.Getenv("INVOCATION_ID")
}

func (b *bare) stageDir(tx string) string { return filepath.Join(b.root, ".ao-update-"+tx) }
func (b *bare) Clean(tx string) {
	if len(tx) == 36 && uuid.Validate(tx) == nil {
		_ = os.RemoveAll(b.stageDir(tx))
	}
}
func (b *bare) Submit(ctx context.Context, o Offer, tx string) error {
	return process.CommandContext(ctx, "python3", "-I", filepath.Join(b.install, "update-daemon.py"),
		"--detach", "--transaction", tx,
		"--bundle", filepath.Join(b.stageDir(tx), o.archive()), "--tag", o.Tag, "--sha256", o.SHA256).Run()
}

func (b *bare) Result(ctx context.Context, o Offer, tx string) string {
	// A live worker may still roll back. A failed probe is not proof of exit.
	out, err := process.CommandContext(ctx, "systemctl", "--user", "show", "ao-update-"+tx+".service", "-p", "ActiveState", "-p", "LoadState").Output()
	if err != nil && !strings.Contains(string(out), "LoadState=not-found\n") {
		return ""
	}
	if !strings.Contains(string(out), "ActiveState=inactive\n") && !strings.Contains(string(out), "ActiveState=failed\n") {
		return ""
	}
	var record struct{ Transaction, Tag, Phase string }
	if !readJSON(filepath.Join(b.root, "update-status.json"), &record) ||
		record.Tag != o.Tag || record.Transaction != tx {
		record.Phase = ""
	}
	if record.Phase != "ready" && b.current.Tag == o.Tag {
		// The candidate can still be running after its worker died during
		// readiness or pairing verification, even with a missing status file.
		return "recovery-required"
	}
	switch record.Phase {
	case "ready":
		if b.current.Tag == o.Tag && b.current.Commit == o.Commit && b.current.Schema == o.Schema && b.current.SHA256 == o.SHA256 {
			return "ready"
		}
		return "recovery-required"
	case "switching", "starting", "rolling-back", "recovery-required":
		return "recovery-required"
	case "rejected", "rolled-back":
		return record.Phase
	default:
		return "interrupted"
	}
}
