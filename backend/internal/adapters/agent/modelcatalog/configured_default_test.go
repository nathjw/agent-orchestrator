package modelcatalog

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func writeConfig(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// isolateHome points every config root discovery consults at an empty temp dir.
func isolateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, key := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "OPENCODE_CONFIG", "OPENCODE_CONFIG_DIR", "OPENCODE_CONFIG_CONTENT"} {
		t.Setenv(key, "")
	}
	managed := openCodeManagedConfigDirs
	openCodeManagedConfigDirs = func() []string { return nil }
	t.Cleanup(func() { openCodeManagedConfigDirs = managed })
	return home
}

// gitRepo is a real git repository with one empty commit, so HEAD resolves.
type gitRepo struct {
	t   *testing.T
	dir string
}

func newGitRepo(t *testing.T) gitRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	r := gitRepo{t: t, dir: t.TempDir()}
	r.git("init", "-q")
	r.commit("init")
	return r
}

func (r gitRepo) git(args ...string) {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (r gitRepo) commit(message string) {
	r.t.Helper()
	r.git("-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", message)
}

func TestOpenCodeDiscoveryMarksUserConfiguredModelAsDefault(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake CLI is a shell script")
	}
	home := isolateHome(t)
	repo := newGitRepo(t)
	writeConfig(t, filepath.Join(home, ".config", "opencode", "opencode.jsonc"), `{
		// user choice
		"$schema": "https://opencode.ai/config.json",
		"model": "openai/gpt-5.4",
	}`)
	binary := filepath.Join(t.TempDir(), "opencode")
	writeConfig(t, binary, "#!/bin/sh\nprintf 'anthropic/claude-sonnet-4-6\\nopenai/gpt-5.4\\n'\n")
	if err := os.Chmod(binary, 0o755); err != nil {
		t.Fatal(err)
	}

	catalog, err := (Discoverer{}).Discover(context.Background(), ports.AgentModelDiscoveryRequest{AgentID: "opencode", Binary: binary, WorkingDir: repo.dir})
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	var defaults []string
	for _, item := range catalog.Models {
		if item.IsDefault {
			defaults = append(defaults, item.ID)
		}
	}
	if len(defaults) != 1 || defaults[0] != "openai/gpt-5.4" {
		t.Fatalf("defaults = %v, want [openai/gpt-5.4]", defaults)
	}
}

// A session can be attached to an existing local branch or seeded from a
// remote branch or tag, so config that exists only on such a ref, not in the
// checkout or at HEAD, must still leave the default unresolved.
func TestConfiguredDefaultUnresolvedWhenAnySeedRefHoldsConfig(t *testing.T) {
	setup := func(t *testing.T) (gitRepo, string) {
		t.Helper()
		home := isolateHome(t)
		writeConfig(t, filepath.Join(home, ".config", "opencode", "opencode.json"), `{"model": "user"}`)
		repo := newGitRepo(t)
		repo.git("branch", "-M", "main")
		return repo, filepath.Join(repo.dir, "opencode.json")
	}
	// commitOnBranch commits the config on branch and returns to main, whose
	// tree and working copy have none.
	commitOnBranch := func(repo gitRepo, config, branch string) {
		repo.git("checkout", "-q", "-b", branch)
		writeConfig(repo.t, config, `{"model": "branch"}`)
		repo.git("add", "opencode.json")
		repo.commit("branch config")
		repo.git("checkout", "-q", "main")
		if _, err := os.Stat(config); !os.IsNotExist(err) {
			repo.t.Fatalf("checkout should not hold the branch config: %v", err)
		}
	}

	t.Run("local branch attached by git worktree add", func(t *testing.T) {
		repo, config := setup(t)
		if got := configuredDefaultModel("opencode", repo.dir, nil); got != "user" {
			t.Fatalf("no config on any ref = %q, want user", got)
		}
		commitOnBranch(repo, config, "feature")
		worktree := filepath.Join(t.TempDir(), "wt")
		repo.git("worktree", "add", "-q", worktree, "feature")
		if _, err := os.Stat(filepath.Join(worktree, "opencode.json")); err != nil {
			t.Fatalf("session worktree should hold the branch config: %v", err)
		}
		if got := configuredDefaultModel("opencode", repo.dir, nil); got != "" {
			t.Errorf("config only on a local branch = %q, want unresolved", got)
		}
	})

	t.Run("remote-tracking branch", func(t *testing.T) {
		repo, config := setup(t)
		commitOnBranch(repo, config, "feature")
		repo.git("update-ref", "refs/remotes/origin/feature", "feature")
		repo.git("branch", "-q", "-D", "feature")
		if got := configuredDefaultModel("opencode", repo.dir, nil); got != "" {
			t.Errorf("config only on a remote branch = %q, want unresolved", got)
		}
	})

	t.Run("tag", func(t *testing.T) {
		repo, config := setup(t)
		commitOnBranch(repo, config, "feature")
		repo.git("tag", "v1", "feature")
		repo.git("branch", "-q", "-D", "feature")
		if got := configuredDefaultModel("opencode", repo.dir, nil); got != "" {
			t.Errorf("config only on a tag = %q, want unresolved", got)
		}
	})
}

func TestApplyConfiguredDefault(t *testing.T) {
	listed := func() []ports.AgentModelInfo {
		return []ports.AgentModelInfo{{ID: "a/one", Label: "one"}, {ID: "b/two", Label: "two"}}
	}

	got := applyConfiguredDefault(listed(), "B/TWO")
	if got[0].IsDefault || !got[1].IsDefault || len(got) != 2 {
		t.Errorf("case-insensitive match = %#v", got)
	}

	got = applyConfiguredDefault(listed(), "c/three")
	if len(got) != 3 || got[2].ID != "c/three" || !got[2].IsDefault {
		t.Errorf("unlisted configured model should be appended as default: %#v", got)
	}

	reported := listed()
	reported[0].IsDefault = true
	got = applyConfiguredDefault(reported, "b/two")
	if !got[0].IsDefault || got[1].IsDefault {
		t.Errorf("a CLI-reported default must win over config: %#v", got)
	}

	for _, configured := range []string{"", "  ", "default", "Default"} {
		if got := applyConfiguredDefault(listed(), configured); len(got) != 2 || got[0].IsDefault || got[1].IsDefault {
			t.Errorf("placeholder %q must not select a default: %#v", configured, got)
		}
	}
}

func TestConfiguredDefaultModelSources(t *testing.T) {
	isolateHome(t)
	workDir := newGitRepo(t).dir

	if got := configuredDefaultModel("codex", workDir, nil); got != "" {
		t.Errorf("agent without a config source = %q, want empty", got)
	}
}

// A repository config file present only in a launch worktree (committed on
// the seed commit) must not be missed: an actual `git worktree add` from HEAD
// carries it even when the checkout has deleted it.
func TestConfiguredDefaultMatchesActualWorktree(t *testing.T) {
	home := isolateHome(t)
	writeConfig(t, filepath.Join(home, ".config", "opencode", "opencode.json"), `{"model": "user"}`)
	repo := newGitRepo(t)
	writeConfig(t, filepath.Join(repo.dir, "opencode.json"), `{"model": "repo"}`)
	repo.git("add", "opencode.json")
	repo.commit("config")
	if err := os.Remove(filepath.Join(repo.dir, "opencode.json")); err != nil {
		t.Fatal(err)
	}
	worktree := filepath.Join(t.TempDir(), "wt")
	repo.git("worktree", "add", "-q", "-b", "session", worktree, "HEAD")
	if _, err := os.Stat(filepath.Join(worktree, "opencode.json")); err != nil {
		t.Fatalf("worktree should contain the committed config: %v", err)
	}
	// The session would run "repo", so "user" must not be shown as default.
	if got := configuredDefaultModel("opencode", repo.dir, nil); got != "" {
		t.Errorf("default with config in the launch worktree = %q, want unresolved", got)
	}
}

func TestStripJSONCKeepsStringsAndDropsTrailingCommas(t *testing.T) {
	got := parseJSONCModelKey([]byte(`{
		/* block */ "url": "https://example.com//x", // line
		"model": "a/b",
	}`))
	if got != "a/b" {
		t.Errorf("model = %q, want a/b", got)
	}
}

func TestConfiguredDefaultFingerprint(t *testing.T) {
	home := isolateHome(t)
	workDir := newGitRepo(t).dir
	if got := discoveryConfigInputs(context.Background(), "opencode", workDir, nil); got != "" {
		t.Fatalf("no configured default must keep the binary-only fingerprint, got %q", got)
	}
	writeConfig(t, filepath.Join(home, ".config", "opencode", "opencode.json"), `{"model": "openai/gpt-5.4"}`)
	if got := discoveryConfigInputs(context.Background(), "opencode", workDir, nil); got != "default=openai/gpt-5.4" {
		t.Fatalf("configured default must feed the fingerprint, got %q", got)
	}
}
