package usage

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCodexDiscoveryPass(t *testing.T) {
	roots := SourceRoots{CodexSessions: t.TempDir(), CodexArchived: t.TempDir()}
	dated := filepath.Join(roots.CodexSessions, "2026", "12", "12")
	root := filepath.Join(dated, "rollout-root.jsonl")
	child := filepath.Join(dated, "rollout-child_1-copy.jsonl")
	archived := filepath.Join(roots.CodexArchived, "child_1.jsonl")
	writeUsageFixture(t, root, codexSessionMetaFixture(t, "root", ""))
	writeUsageFixture(t, child, codexSessionMetaFixture(t, "child_1", "other"))
	writeUsageFixture(t, filepath.Join(dated, "rollout-child_11.jsonl"), codexSessionMetaFixture(t, "child_11", "root"))
	c := NewCollector(nil, roots, nil)
	lookup := func(pass *discoveryPass, id, parent, want string) {
		t.Helper()
		if want != "" {
			want = canonicalUsagePath(t, want)
		}
		if path, err := pass.discoverCodexPath(t.Context(), id, parent); err != nil || path != want {
			t.Fatalf("lookup %q with parent %q got %q, %v, want %q", id, parent, path, err, want)
		}
	}
	pass := c.discovery()
	lookup(pass, "root", "", root)
	lookup(pass, "child_1", "root", "")
	// File contents can change while the list is shared.
	writeUsageFixture(t, child, codexSessionMetaFixture(t, "child_1", "root"))
	lookup(pass, "child_1", "root", child)
	old := time.Unix(1000, 0)
	mustNoError(t, os.Chtimes(child, old, old))
	writeUsageFixture(t, archived, codexSessionMetaFixture(t, "child_1", "root"))
	lookup(pass, "child_1", "root", child)
	lookup(c.discovery(), "child_1", "root", archived)
	mustNoError(t, os.Remove(child))
	lookup(pass, "child_1", "root", "")
}

func TestCodexDiscoveryBoundsMatchesPerRoot(t *testing.T) {
	roots := SourceRoots{CodexSessions: t.TempDir(), CodexArchived: t.TempDir()}
	dated := filepath.Join(roots.CodexSessions, "2026", "12", "12")
	for i := range 128 {
		writeUsageFixture(t, filepath.Join(dated, fmt.Sprintf("wanted-%03d.jsonl", i)), codexSessionMetaFixture(t, "other", ""))
		writeUsageFixture(t, filepath.Join(roots.CodexArchived, fmt.Sprintf("other-%03d.jsonl", i)), "")
	}
	archived := filepath.Join(roots.CodexArchived, "wanted.jsonl")
	writeUsageFixture(t, archived, codexSessionMetaFixture(t, "wanted", ""))
	old := time.Unix(1000, 0)
	mustNoError(t, os.Chtimes(archived, old, old))
	writeUsageFixture(t, filepath.Join(dated, "wanted-128.jsonl"), codexSessionMetaFixture(t, "wanted", ""))
	c := NewCollector(nil, roots, nil)
	if path, err := c.discovery().discoverCodexPath(t.Context(), "wanted", ""); err != nil || path != canonicalUsagePath(t, archived) {
		t.Fatal(path, err)
	}
}

func BenchmarkCodexDiscovery(b *testing.B) {
	root := b.TempDir()
	for day := 1; day <= 20; day++ {
		dir := filepath.Join(root, "2026", "12", fmt.Sprintf("%02d", day))
		if err := os.MkdirAll(dir, 0700); err != nil {
			b.Fatal(err)
		}
		for i := range 50 {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("rollout-12345678-1234-1234-1234-%012d.jsonl", i)), nil, 0600); err != nil {
				b.Fatal(err)
			}
		}
	}
	c := NewCollector(nil, SourceRoots{CodexSessions: root, CodexArchived: b.TempDir()}, nil)
	for b.Loop() {
		pass := c.discovery()
		for i := range defaultDiscoveryLimit {
			id := fmt.Sprintf("abcdef12-1234-1234-1234-%012d", i)
			if path, err := pass.discoverCodexPath(b.Context(), id, ""); err != nil || path != "" {
				b.Fatal(path, err)
			}
		}
	}
}
