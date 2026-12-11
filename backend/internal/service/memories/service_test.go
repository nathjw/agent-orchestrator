package memories

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

type configuration struct {
	directory string
	projects  []domain.ProjectRecord
}

func (c *configuration) MemoryDirectory(context.Context) (string, error) { return c.directory, nil }
func (c *configuration) GetProject(_ context.Context, id string) (domain.ProjectRecord, bool, error) {
	for _, p := range c.projects {
		if p.ID == id {
			return p, true, nil
		}
	}
	return domain.ProjectRecord{}, false, nil
}
func (c *configuration) ListProjects(context.Context) ([]domain.ProjectRecord, error) {
	return c.projects, nil
}
func fixture(t *testing.T) (*Service, *configuration, string) {
	t.Helper()
	dir := t.TempDir()
	config := &configuration{directory: dir}
	return New(config, config), config, dir
}
func write(t *testing.T, directory, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}
func code(t *testing.T, err error, want string) {
	t.Helper()
	var value *apierr.Error
	if !errors.As(err, &value) || value.Code != want {
		t.Fatalf("error=%v, want %s", err, want)
	}
}
func TestCRUDAndExternalChanges(t *testing.T) {
	svc, _, dir := fixture(t)
	ctx := t.Context()
	initial, err := svc.Collection(ctx, "")
	if err != nil || initial.Repository || len(initial.Files) != 0 {
		t.Fatalf("%+v %v", initial, err)
	}
	saved, err := svc.Save(ctx, "", dir, "MEMORY.md", "# Index", "")
	if err != nil {
		t.Fatal(err)
	}
	read, err := svc.Read(ctx, "", dir, "MEMORY.md")
	if err != nil || read != saved {
		t.Fatalf("%+v %v", read, err)
	}
	_, err = svc.Save(ctx, "", dir, "MEMORY.md", "overwrite", "")
	code(t, err, "MEMORY_CHANGED")
	write(t, dir, "MEMORY.md", "agent edit")
	_, err = svc.Save(ctx, "", dir, "MEMORY.md", "overwrite", saved.Revision)
	code(t, err, "MEMORY_CHANGED")
	code(t, svc.Delete(ctx, "", dir, "MEMORY.md", saved.Revision), "MEMORY_CHANGED")
	current, err := svc.Read(ctx, "", dir, "MEMORY.md")
	if err != nil {
		t.Fatal(err)
	}
	saved, err = svc.Save(ctx, "", dir, "MEMORY.md", "# Updated", current.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(ctx, "", dir, "MEMORY.md", saved.Revision); err != nil {
		t.Fatal(err)
	}
	_, err = svc.Read(ctx, "", dir, "MEMORY.md")
	code(t, err, "MEMORY_NOT_FOUND")
}
func TestScopeResolutionAndChangedConfiguration(t *testing.T) {
	svc, config, host := fixture(t)
	project := t.TempDir()
	config.projects = []domain.ProjectRecord{{ID: "inherited"}, {ID: "same", Config: domain.ProjectConfig{MemoryDirectory: host}}, {ID: "own", Config: domain.ProjectConfig{MemoryDirectory: project}}}
	for _, id := range []string{"inherited", "same"} {
		collection, err := svc.Collection(t.Context(), id)
		if err != nil || collection.Scope != "host" || collection.Directory != host {
			t.Fatalf("%+v %v", collection, err)
		}
		_, err = svc.Save(t.Context(), id, host, "new.md", "value", "")
		code(t, err, "MEMORY_HOST_SCOPE")
	}
	for _, hostDir := range []string{host, ""} {
		config.directory = hostDir
		collection, err := svc.Collection(t.Context(), "own")
		if err != nil || collection.Scope != "project" || collection.Directory != project {
			t.Fatalf("%+v %v", collection, err)
		}
	}
	_, err := svc.Save(t.Context(), "own", project, "new.md", "value", "")
	if err != nil {
		t.Fatal(err)
	}
	config.projects[2].Config.MemoryDirectory = t.TempDir()
	_, err = svc.Save(t.Context(), "own", project, "new.md", "value", "")
	code(t, err, "MEMORY_ROOT_CHANGED")
	_, err = svc.Collection(t.Context(), "missing")
	code(t, err, "PROJECT_NOT_FOUND")
	empty, err := svc.Collection(t.Context(), "")
	if err != nil || empty.Directory != "" {
		t.Fatalf("%+v %v", empty, err)
	}
}
func TestConfinedPathsAndBoundedMarkdown(t *testing.T) {
	svc, _, dir := fixture(t)
	outside := t.TempDir()
	write(t, outside, "secret.md", "private")
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "nested/good.md", "memory")
	write(t, dir, "ordinary.txt", "skip")
	for _, name := range []string{"../secret.md", "/outside.md", ".git/config.md", "nested/../../secret.md", "a\\b.md", "file.txt", "nested/.hidden.md"} {
		_, err := svc.Save(t.Context(), "", dir, name, "bad", "")
		code(t, err, "MEMORY_PATH_INVALID")
	}
	if err := os.Symlink(outside, filepath.Join(dir, "escape")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(dir, "link.md")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"escape/secret.md", "link.md"} {
		_, err := svc.Read(t.Context(), "", dir, name)
		code(t, err, "MEMORY_PATH_INVALID")
		_, err = svc.Save(t.Context(), "", dir, name, "bad", "")
		code(t, err, "MEMORY_PATH_INVALID")
	}
	collection, err := svc.Collection(t.Context(), "")
	if err != nil || !reflect.DeepEqual(collection.Files, []string{"nested/good.md"}) {
		t.Fatalf("%+v %v", collection, err)
	}
	for _, content := range []string{strings.Repeat("x", MaxFileBytes+1), string([]byte{0xff})} {
		_, err := svc.Save(t.Context(), "", dir, "bad.md", content, "")
		code(t, err, "MEMORY_FILE_INVALID")
		write(t, dir, "bad.md", content)
		_, err = svc.Read(t.Context(), "", dir, "bad.md")
		code(t, err, "MEMORY_FILE_INVALID")
	}
}
func TestCanonicalHostScope(t *testing.T) {
	svc, config, dir := fixture(t)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	config.projects = []domain.ProjectRecord{{ID: "alias", Config: domain.ProjectConfig{MemoryDirectory: alias}}}
	collection, err := svc.Collection(t.Context(), "alias")
	if err != nil || collection.Scope != "host" {
		t.Fatalf("%+v %v", collection, err)
	}
	_, err = svc.Save(t.Context(), "alias", dir, "new.md", "test", "")
	code(t, err, "MEMORY_HOST_SCOPE")
}
func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
func repoFixture(t *testing.T) (*Service, *configuration, string, string) {
	t.Helper()
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	dir := filepath.Join(base, "memories")
	peer := filepath.Join(base, "peer")
	runGit(t, base, "init", "--bare", "--initial-branch=main", remote)
	runGit(t, base, "clone", remote, dir)
	runGit(t, dir, "config", "user.name", "Memory test")
	runGit(t, dir, "config", "user.email", "test@example.invalid")
	write(t, dir, "MEMORY.md", "# Memories\n")
	runGit(t, dir, "add", "MEMORY.md")
	runGit(t, dir, "commit", "-m", "initial")
	runGit(t, dir, "push", "-u", "origin", "main")
	runGit(t, base, "clone", remote, peer)
	runGit(t, peer, "config", "user.name", "Peer test")
	runGit(t, peer, "config", "user.email", "peer@example.invalid")
	config := &configuration{directory: dir}
	return New(config, config), config, dir, peer
}
func TestBackgroundPushPullAndDeletion(t *testing.T) {
	svc, config, dir, peer := repoFixture(t)
	config.projects = []domain.ProjectRecord{{ID: "same", Config: domain.ProjectConfig{MemoryDirectory: dir}}}
	write(t, dir, "fact.md", "new fact")
	if err := svc.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	status, err := svc.Collection(t.Context(), "")
	if err != nil || status.SyncError != "" || status.LastSync == "" {
		t.Fatalf("%+v %v", status, err)
	}
	runGit(t, peer, "pull", "--ff-only")
	content, err := os.ReadFile(filepath.Join(peer, "fact.md"))
	if err != nil || string(content) != "new fact" {
		t.Fatalf("%s %v", content, err)
	}
	write(t, peer, "from-peer.md", "from another host")
	runGit(t, peer, "add", "from-peer.md")
	runGit(t, peer, "commit", "-m", "peer")
	runGit(t, peer, "push")
	if err := svc.Sync(t.Context(), "", dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "from-peer.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "fact.md")); err != nil {
		t.Fatal(err)
	}
	if err := svc.Sync(t.Context(), "", dir); err != nil {
		t.Fatal(err)
	}
	runGit(t, peer, "pull", "--ff-only")
	if _, err := os.Stat(filepath.Join(peer, "fact.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}
func TestSyncAlreadyStagedDeletion(t *testing.T) {
	for _, scenario := range []string{"git rm", "retry failed commit", "staged deletion with edits"} {
		t.Run(scenario, func(t *testing.T) {
			svc, _, dir, peer := repoFixture(t)
			before := runGit(t, dir, "rev-parse", "HEAD")
			if scenario == "retry failed commit" {
				if err := os.Remove(filepath.Join(dir, "MEMORY.md")); err != nil {
					t.Fatal(err)
				}
				// Fail only the commit, after sync has staged the deletion.
				runGit(t, dir, "config", "commit.gpgsign", "true")
				runGit(t, dir, "config", "gpg.program", filepath.Join(t.TempDir(), "missing-signer"))
				err := svc.Sync(t.Context(), "", dir)
				if err == nil || !strings.Contains(err.Error(), "git commit failed") {
					t.Fatalf("expected commit failure, got %v", err)
				}
				if runGit(t, dir, "rev-parse", "HEAD") != before {
					t.Fatal("failed commit changed HEAD")
				}
				runGit(t, dir, "config", "commit.gpgsign", "false")
			} else {
				runGit(t, dir, "rm", "MEMORY.md")
			}
			if got := runGit(t, dir, "diff", "--cached", "--name-status"); got != "D\tMEMORY.md" {
				t.Fatalf("expected staged deletion, got %q", got)
			}
			if scenario == "staged deletion with edits" {
				write(t, dir, "fact.md", "new fact")
			}
			if err := svc.Sync(t.Context(), "", dir); err != nil {
				t.Fatal(err)
			}
			if got := runGit(t, dir, "status", "--porcelain"); got != "" {
				t.Fatalf("sync left changes: %s", got)
			}
			runGit(t, peer, "pull", "--ff-only")
			if _, err := os.Stat(filepath.Join(peer, "MEMORY.md")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("deletion was not pushed: %v", err)
			}
			if runGit(t, peer, "rev-parse", "HEAD") != runGit(t, dir, "rev-parse", "HEAD") {
				t.Fatal("remote and local commits differ")
			}
			if scenario == "staged deletion with edits" && runGit(t, peer, "show", "HEAD:fact.md") != "new fact" {
				t.Fatal("new memory was not pushed")
			}
			status, err := svc.Collection(t.Context(), "")
			if err != nil || status.SyncError != "" || status.LastSync == "" {
				t.Fatalf("%+v %v", status, err)
			}
		})
	}
}
func TestSyncStagedRename(t *testing.T) {
	for _, scenario := range []struct{ from, to string }{
		{"old.md", "new.md"},
		{"old.txt", "new.md"},
		{"old.md", "new.txt"},
	} {
		t.Run(scenario.from+" to "+scenario.to, func(t *testing.T) {
			svc, _, dir, peer := repoFixture(t)
			write(t, dir, scenario.from, "retained fact")
			runGit(t, dir, "add", scenario.from)
			runGit(t, dir, "commit", "-m", "seed rename source")
			runGit(t, dir, "push")
			runGit(t, peer, "pull", "--ff-only")
			runGit(t, dir, "config", "diff.renames", "true")
			runGit(t, dir, "mv", scenario.from, scenario.to)
			if got := runGit(t, dir, "diff", "--cached", "--name-status"); got != "R100\t"+scenario.from+"\t"+scenario.to {
				t.Fatalf("expected staged rename, got %q", got)
			}
			before := runGit(t, dir, "rev-parse", "HEAD")
			indexBefore := runGit(t, dir, "write-tree")
			err := svc.Sync(t.Context(), "", dir)
			if scenario.from == "old.txt" || scenario.to == "new.txt" {
				if err == nil || !strings.Contains(err.Error(), "unrelated files are staged") {
					t.Fatalf("expected unrelated-path refusal, got %v", err)
				}
				if runGit(t, dir, "rev-parse", "HEAD") != before || runGit(t, dir, "write-tree") != indexBefore {
					t.Fatal("refused rename changed local commit or index")
				}
				runGit(t, peer, "pull", "--ff-only")
				if runGit(t, peer, "rev-parse", "HEAD") != before {
					t.Fatal("refused rename changed remote history")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := runGit(t, dir, "status", "--porcelain"); got != "" {
				t.Fatalf("sync left changes: %s", got)
			}
			if runGit(t, dir, "rev-parse", "HEAD^") != before {
				t.Fatal("rename was not committed in a single commit")
			}
			runGit(t, peer, "pull", "--ff-only")
			if runGit(t, peer, "rev-parse", "HEAD") != runGit(t, dir, "rev-parse", "HEAD") {
				t.Fatal("rename was not pushed")
			}
			if _, err := os.Stat(filepath.Join(peer, scenario.from)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("rename source still exists remotely: %v", err)
			}
			if got := runGit(t, peer, "show", "HEAD:"+scenario.to); got != "retained fact" {
				t.Fatalf("rename destination lost content: %q", got)
			}
		})
	}
}
func TestSyncPreservesUnrelatedChangesAndDivergentHistory(t *testing.T) {
	svc, _, dir, peer := repoFixture(t)
	write(t, dir, "secret.txt", "do not commit")
	runGit(t, dir, "add", "secret.txt")
	write(t, dir, "fact.md", "local")
	before := runGit(t, dir, "rev-parse", "HEAD")
	if err := svc.Sync(t.Context(), "", dir); err == nil {
		t.Fatal("accepted unrelated staged file")
	}
	if runGit(t, dir, "rev-parse", "HEAD") != before {
		t.Fatal("committed unrelated state")
	}
	runGit(t, dir, "reset", "--", "secret.txt")
	if err := os.Remove(filepath.Join(dir, "secret.txt")); err != nil {
		t.Fatal(err)
	}
	write(t, peer, "other.md", "remote")
	runGit(t, peer, "add", "other.md")
	runGit(t, peer, "commit", "-m", "remote change")
	runGit(t, peer, "push")
	remoteBefore := runGit(t, peer, "rev-parse", "HEAD")
	err := svc.Sync(t.Context(), "", dir)
	if err == nil || !strings.Contains(err.Error(), "diverged") {
		t.Fatalf("%v", err)
	}
	if runGit(t, dir, "show", "HEAD:fact.md") != "local" {
		t.Fatal("local memory lost")
	}
	if runGit(t, peer, "rev-parse", "HEAD") != remoteBefore {
		t.Fatal("remote history changed")
	}
	status, err := svc.Collection(t.Context(), "")
	if err != nil || status.SyncError == "" || status.LastSync != "" {
		t.Fatalf("%+v %v", status, err)
	}
}
func TestRepositoryMustBeExactRootAndWorkerStops(t *testing.T) {
	svc, config, dir, _ := repoFixture(t)
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	config.directory = sub
	status, err := svc.Collection(t.Context(), "")
	if err != nil || status.Repository {
		t.Fatalf("%+v %v", status, err)
	}
	if err := svc.Sync(t.Context(), "", sub); err == nil {
		t.Fatal("synced enclosing repository")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	select {
	case <-svc.Start(ctx):
	case <-time.After(time.Second):
		t.Fatal("worker did not stop")
	}
}

func TestSaveKeepsExistingPermissions(t *testing.T) {
	svc, _, directory := fixture(t)
	write(t, directory, "memory.md", "old")
	if err := os.Chmod(filepath.Join(directory, "memory.md"), 0o640); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(filepath.Join(directory, "memory.md"))
	if err != nil {
		t.Fatal(err)
	}
	file, err := svc.Read(t.Context(), "", directory, "memory.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Save(t.Context(), "", directory, file.Path, "new", file.Revision); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(filepath.Join(directory, "memory.md"))
	if err != nil {
		t.Fatal(err)
	}
	if before.Mode().Perm() != after.Mode().Perm() {
		t.Fatalf("mode changed from %s to %s", before.Mode(), after.Mode())
	}
}
func TestGitOutputIsBounded(t *testing.T) {
	var output = boundedOutput{limit: 4}
	if _, err := output.ReadFrom(strings.NewReader("oversized")); err == nil {
		t.Fatal("unbounded command output")
	}
	if output.Len() > 4 {
		t.Fatalf("buffer grew to %d", output.Len())
	}
}
