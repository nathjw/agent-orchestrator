package grok

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/hookutil"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Grok Build shows a full-screen "Do you trust the contents of this
// directory?" dialog on first launch in an untrusted directory, with "n"
// bound to "No, quit". AO's after-start prompt is typed into that dialog, so
// the first "n" in the task quits Grok before it does any work (#8244). AO
// therefore records trust for the session workspace before launch, the same
// way the Kimi and Claude Code adapters pre-record their trust dialogs.
//
// Trust layout (verified against Grok Build 2.0.31): one table per folder in
// $GROK_HOME/trusted_folders.toml (default ~/.grok/trusted_folders.toml),
// keyed by the absolute repository root. A linked worktree shares the key of
// its main checkout; an entry for the worktree itself is ignored:
//
//	[folders.'/abs/path']
//	trusted = true
//	decided_at = <unix seconds>
const (
	grokTrustedFoldersFile = "trusted_folders.toml"
	grokTrustedFoldersKey  = "folders"
)

// grokTrustMu keeps concurrent spawns from each dropping the others' entry.
var grokTrustMu sync.Mutex

// PreLaunch records the session's repository as trusted in the Grok home the
// launched process reads, so the trust dialog cannot swallow the first prompt.
func (p *Plugin) PreLaunch(ctx context.Context, cfg ports.LaunchConfig) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(cfg.WorkspacePath) == "" {
		return nil
	}
	home, err := p.NativeSessionConfigDir(ctx, cfg.Env)
	if err != nil || strings.TrimSpace(home) == "" {
		return nil //nolint:nilerr // Grok can still ask for folder trust interactively.
	}
	return ensureGrokFolderTrusted(filepath.Join(home, grokTrustedFoldersFile), cfg.WorkspacePath, time.Now())
}

func ensureGrokFolderTrusted(trustPath, workspacePath string, now time.Time) error {
	grokTrustMu.Lock()
	defer grokTrustMu.Unlock()
	// A trust file linked from a dotfiles repo is updated there, not replaced,
	// even when the link's target does not exist yet.
	if target, err := filepath.EvalSymlinks(trustPath); err == nil {
		trustPath = target
	} else if link, lerr := os.Readlink(trustPath); lerr == nil {
		if !filepath.IsAbs(link) {
			link = filepath.Join(filepath.Dir(trustPath), link)
		}
		trustPath = link
	}
	folder, err := filepath.Abs(workspacePath)
	if err != nil {
		return fmt.Errorf("grok: resolve workspace: %w", err)
	}
	folder = grokTrustFolder(folder)
	if home, err := os.UserHomeDir(); filepath.Dir(folder) == folder || err == nil && sameGrokFolder(folder, home) {
		return nil // Grok never gates these, and an entry would be too broad.
	}
	folders := []string{folder}
	// Record the real path too when it differs (macOS /tmp is /private/tmp),
	// since either form may be what Grok compares against.
	if resolved, err := filepath.EvalSymlinks(folder); err == nil && !sameGrokFolder(resolved, folder) {
		folders = append(folders, resolved)
	}

	data, err := os.ReadFile(trustPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("grok: read %s: %w", trustPath, err)
	}
	existing, ok := grokTrustedFolderKeys(data)
	if !ok {
		return nil // Leave a trust file AO cannot round-trip untouched; Grok owns the fallback dialog.
	}

	if grokFolderDeclined(existing, folder) {
		return nil
	}

	var block bytes.Buffer
	for _, f := range folders {
		if grokFolderKnown(existing, f) {
			continue
		}
		key, ok := grokTOMLKey(f)
		if !ok {
			continue
		}
		fmt.Fprintf(&block, "[%s.%s]\ntrusted = true\ndecided_at = %d\n\n", grokTrustedFoldersKey, key, now.Unix())
	}
	if block.Len() == 0 {
		return nil
	}

	// Append rather than re-encode so Grok's own entries keep their layout.
	out := append([]byte(nil), data...)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	if len(bytes.TrimSpace(out)) > 0 {
		out = append(out, '\n')
	}
	out = append(out, bytes.TrimRight(block.Bytes(), "\n")...)
	out = append(out, '\n')
	if keys, ok := grokTrustedFolderKeys(out); !ok || !grokFolderKnown(keys, folder) {
		return nil // Never write a file that would no longer parse as the trust table.
	}
	if err := os.MkdirAll(filepath.Dir(trustPath), 0o700); err != nil {
		return fmt.Errorf("grok: create trust dir: %w", err)
	}
	if err := hookutil.AtomicWriteFile(trustPath, out, 0o600); err != nil {
		return fmt.Errorf("grok: write %s: %w", trustPath, err)
	}
	return nil
}

// grokTrustedFolderKeys returns the folder keys already recorded in the trust
// file. ok=false means the file is not a trust table AO can safely extend.
func grokTrustedFolderKeys(data []byte) (map[string]any, bool) {
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, true
	}
	var doc map[string]any
	if err := toml.Unmarshal(data, &doc); err != nil || doc == nil {
		return nil, false
	}
	raw, present := doc[grokTrustedFoldersKey]
	if !present {
		return map[string]any{}, true
	}
	folders, ok := raw.(map[string]any)
	if !ok {
		return nil, false
	}
	return folders, true
}

func grokFolderKnown(folders map[string]any, folder string) bool {
	for key := range folders {
		if sameGrokFolder(key, folder) {
			return true
		}
	}
	return false
}

// grokFolderDeclined reports a recorded decision other than "trusted" for the
// folder, under any path that leads to it. It covers every spelling, because
// Grok may look up a different one from the one the user declined.
func grokFolderDeclined(folders map[string]any, folder string) bool {
	target := resolvedGrokFolder(folder)
	for key, value := range folders {
		record, _ := value.(map[string]any)
		if trusted, _ := record["trusted"].(bool); !trusted && sameGrokFolder(resolvedGrokFolder(key), target) {
			return true
		}
	}
	return false
}

func resolvedGrokFolder(folder string) string {
	if resolved, err := filepath.EvalSymlinks(folder); err == nil {
		return resolved
	}
	return folder
}

func sameGrokFolder(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// grokTOMLKey quotes a folder path as a TOML key: a literal string like Grok
// writes, or a basic string when the path contains a single quote. Paths with
// control characters are skipped and left to Grok's dialog.
func grokTOMLKey(folder string) (string, bool) {
	for _, r := range folder {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	if !strings.Contains(folder, "'") {
		return "'" + folder + "'", true
	}
	return strconv.Quote(folder), true
}

// grokTrustFolder is the folder Grok keys trust on: the repository root, which
// for a linked worktree is its main checkout. Outside a repository, or where
// the links cannot be followed, it is the folder itself.
func grokTrustFolder(folder string) string {
	for root := folder; ; root = filepath.Dir(root) {
		info, err := os.Lstat(filepath.Join(root, ".git"))
		if err == nil {
			if main, ok := mainCheckout(root); ok {
				return main
			}
			// An empty or partial .git directory is not a repository.
			if _, err := os.Stat(filepath.Join(root, ".git", "HEAD")); err == nil || !info.IsDir() {
				return root
			}
		}
		if filepath.Dir(root) == root {
			return folder
		}
	}
}

// mainCheckout follows a worktree's .git file to the checkout that owns the
// shared repository. Submodules and bare repositories have none.
func mainCheckout(worktree string) (string, bool) {
	link, err := os.ReadFile(filepath.Join(worktree, ".git")) //nolint:gosec // session workspace
	if err != nil {
		return "", false
	}
	gitDir, ok := strings.CutPrefix(strings.TrimSpace(string(link)), "gitdir: ")
	if !ok {
		return "", false
	}
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(worktree, gitDir)
	}
	data, err := os.ReadFile(filepath.Join(gitDir, "commondir")) //nolint:gosec // git-owned link
	if err != nil {
		return "", false
	}
	common := strings.TrimSpace(string(data))
	if !filepath.IsAbs(common) {
		common = filepath.Join(gitDir, common)
	}
	if filepath.Base(common) != ".git" {
		return "", false
	}
	return filepath.Dir(common), true
}
