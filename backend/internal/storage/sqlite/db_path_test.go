package sqlite

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestOpenPreservesDataDirectoryCharacters(t *testing.T) {
	for _, tc := range []struct{ name, directory string }{
		{"fragment", "state#one"}, {"query", "state?one"}, {"percent", "state%23one"}, {"unicode", "state space 日本語"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if runtime.GOOS == "windows" && tc.name == "query" {
				t.Skip("question mark is not a Windows filename character")
			}
			dir := filepath.Join(t.TempDir(), tc.directory)
			st, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			if err := st.UpsertProject(context.Background(), domain.ProjectRecord{ID: "marker", Path: filepath.Join(dir, "repo")}); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(dir, "ao.db")); err != nil {
				t.Fatalf("database not created in requested directory: %v", err)
			}
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			row, ok, err := reopened.GetProject(context.Background(), "marker")
			if err != nil || !ok || row.Path != filepath.Join(dir, "repo") {
				t.Fatalf("reopened wrong database: row=%+v ok=%v err=%v", row, ok, err)
			}
		})
	}
}

func TestFragmentPathsKeepDatabasesIsolated(t *testing.T) {
	base := t.TempDir()
	first, err := Open(filepath.Join(base, "data#first"))
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if err := first.UpsertProject(context.Background(), domain.ProjectRecord{ID: "private-to-first", Path: "/first"}); err != nil {
		t.Fatal(err)
	}
	second, err := Open(filepath.Join(base, "data#second"))
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if _, ok, err := second.GetProject(context.Background(), "private-to-first"); err != nil || ok {
		t.Fatalf("distinct data paths shared records: found=%v err=%v", ok, err)
	}
}

func TestDatabaseURIPreservesWindowsPaths(t *testing.T) {
	for _, dir := range []string{`C:\Users\AO\state#one`, `\\server\share\state%23one`} {
		uri := databaseURI(dir)
		decoded, err := url.PathUnescape(strings.TrimPrefix(uri, "file:"))
		if err != nil || decoded != filepath.Join(dir, "ao.db") {
			t.Fatalf("path did not round trip: %q => %q (%v)", dir, decoded, err)
		}
		if strings.HasPrefix(uri, "file://") {
			t.Fatalf("filesystem path became a URI authority: %q", uri)
		}
	}
}
