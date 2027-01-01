package sessionsearch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type emptySourceStore struct{ Store }

func (emptySourceStore) GetSessionSearchSource(context.Context, string) (domain.SessionSearchSource, bool, error) {
	return domain.SessionSearchSource{}, false, nil
}

func BenchmarkCodexMissingTranscripts(b *testing.B) {
	root := b.TempDir()
	for day := 1; day <= 10; day++ {
		dir := filepath.Join(root, "2026", "09", fmt.Sprint(day))
		if err := os.MkdirAll(dir, 0700); err != nil {
			b.Fatal(err)
		}
		for i := range 50 {
			name := fmt.Sprintf("rollout-2026-09-%02dT12-00-00-019a0000-0000-7000-8000-%012d.jsonl", day, i)
			if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
				b.Fatal(err)
			}
		}
	}
	svc := New(Options{Store: emptySourceStore{}, Roots: TranscriptRoots{CodexSessions: root}})
	targets := make([]domain.SessionSearchTarget, 100)
	for i := range targets {
		targets[i] = domain.SessionSearchTarget{ID: domain.SessionID(fmt.Sprint(i)), Harness: domain.HarnessCodex, NativeSessionID: fmt.Sprintf("019a1111-0000-7000-8000-%012d", i)}
	}
	for b.Loop() {
		svc.newNativePlanner().forEachNativePlan(b.Context(), targets, func(p nativePlan) bool {
			if p.outcome != nativeMissing {
				b.Fatal(p.outcome)
			}
			return true
		})
	}
}

func TestCodexLookupSharesOneSnapshotPerPass(t *testing.T) {
	const id = "019a1111-0000-7000-8000-000000000001"
	dir := t.TempDir()
	active, archived := filepath.Join(dir, "sessions"), filepath.Join(dir, "archive")
	write := func(root, name string) string {
		t.Helper()
		day := filepath.Join(root, "2026", "10", "31")
		if err := os.MkdirAll(day, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(day, name+".jsonl")
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			t.Fatal(err)
		}
		return resolved
	}
	svc := New(Options{Roots: TranscriptRoots{CodexSessions: active, CodexArchived: archived}})
	pass := svc.newNativePlanner()
	// Enumeration is lazy. These files appear after the pass starts.
	current := write(active, "rollout-"+id)
	first := write(archived, "rollout-"+id+"-copy")
	legacy := write(active, "rollout-legacy-task")
	check := func(p *nativePlanner, key, want string) {
		t.Helper()
		got, err := p.locateCodexTranscript(key)
		if err != nil || got != want {
			t.Fatalf("lookup %q = %q, %v, want %q", key, got, err, want)
		}
	}
	check(pass, id, first)
	check(pass, "legacy-task", legacy)
	if err := os.Remove(first); err != nil {
		t.Fatal(err)
	}
	check(pass, id, current)
	late := write(active, "rollout-late")
	check(pass, "late", "")
	check(svc.newNativePlanner(), "late", late)
}

func TestCodexLookupRechecksContainment(t *testing.T) {
	root := t.TempDir()
	day := filepath.Join(root, "2026", "10", "31")
	if err := os.MkdirAll(day, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(day, "rollout-target.jsonl")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	pass := New(Options{Roots: TranscriptRoots{CodexSessions: root}}).newNativePlanner()
	if got, err := pass.locateCodexTranscript("target"); err != nil || got == "" {
		t.Fatal(got, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.jsonl")
	if err := os.WriteFile(outside, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if got, err := pass.locateCodexTranscript("target"); err != nil || got != "" {
		t.Fatalf("escaped provider root: %q, %v", got, err)
	}
}
