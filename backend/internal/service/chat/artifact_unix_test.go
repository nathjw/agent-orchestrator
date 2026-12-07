//go:build unix

package chat_test

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"

	"github.com/aoagents/agent-orchestrator/backend/internal/sessionartifacts"
)

// A FIFO reported as a page must not hang the report.
func TestPresentArtifactRejectsAFIFOWithoutBlocking(t *testing.T) {
	h, _ := steerHarness(t)
	dir := sessionartifacts.Dir(h.rendersDir, testSession)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe.html"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := artifactService(h).PresentArtifacts(context.Background(), testSession, domain.ArtifactPresentInput{Paths: []string{"pipe.html"}, Show: true}); err == nil {
		t.Fatal("accepted FIFO")
	}
	if rows := artifactRows(t, h); len(rows) != 0 {
		t.Fatalf("rows = %+v, want none", rows)
	}
}

// On Unix a backslash is a file name character, but the artifact file route
// reads it as a separator, so such a page could never load in the thread.
func TestPresentArtifactRejectsABackslashName(t *testing.T) {
	h, _ := steerHarness(t)
	writeArtifact(t, sessionartifacts.Dir(h.rendersDir, testSession), `q3\report.html`)
	if _, err := artifactService(h).PresentArtifacts(context.Background(), testSession, domain.ArtifactPresentInput{Paths: []string{`q3\report.html`}, Show: true}); err == nil {
		t.Fatal("accepted backslash")
	}
	if rows := artifactRows(t, h); len(rows) != 0 {
		t.Fatalf("rows = %+v, want none", rows)
	}
}
