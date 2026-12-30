package session

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func checkOriginal(t *testing.T, svc *Service, input WorkspaceSelectionRevisionInput, path, want string) {
	t.Helper()
	got, err := svc.GetWorkspaceSelectionFileRevision(t.Context(), "ao-1", input)
	if err != nil {
		t.Fatalf("%s %s: %v", input.Path, input.Side, err)
	}
	content := got.Content
	if got.Binary {
		data, err := base64.StdEncoding.DecodeString(content)
		if err != nil || got.Encoding != "base64" {
			t.Fatal("Missing binary bytes")
		}
		content = string(data)
	} else if got.Encoding != "utf-8" {
		t.Fatal(got.Encoding)
	}
	if !got.Exists || got.Truncated || got.Size != int64(len(want)) || content != want || got.Revision != hashWorkspaceReviewValue(want) ||
		got.OriginalPath != path || got.FileFingerprint != input.ExpectedFileFingerprint || got.Path != input.Path || got.Side != input.Side || got.WorkspaceVersion == "" {
		t.Fatalf("wrong original %s %s, received %s (%d bytes)", input.Path, input.Side, got.OriginalPath, got.Size)
	}
}

func TestWorkspaceOriginalOnlyServesSelectedCompleteSides(t *testing.T) {
	repo := newWorkspaceRepo(t)
	old := "one\ntwo\nthree\nfour\n"
	base := commitWorkspaceFile(t, repo, "old.txt", old, "base")
	runGit(t, repo, "mv", "old.txt", "new.txt")
	runGit(t, repo, "rm", "src/app.go")
	long := strings.Repeat("x", maxWorkspaceFileBytes+1)
	files := map[string]string{"README.md": "café 🏔\r\n", "new.txt": old + "five\n", "empty.txt": "", "map.png": "\x89PNG\r\n\x1a\n\x00\xff", "long.txt": long, "big.txt": strings.Repeat("x", maxWorkspaceRevisionBytes+1)}
	for name, data := range files {
		writeWorkspaceFile(t, repo, name, data)
	}
	svc := workspaceReviewService(t, repo)
	current, err := svc.GetWorkspaceManifest(t.Context(), "ao-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(current.Files) != len(files)+1 {
		t.Fatalf("manifest: %+v", current.Files)
	}
	before := map[string]string{"README.md": "hello\n", "old.txt": old, "src/app.go": "package main\n"}
	for _, entry := range current.Files {
		file, err := svc.GetWorkspaceFile(t.Context(), "ao-1", entry.Path, "")
		if err != nil {
			t.Fatal(err)
		}
		input := WorkspaceSelectionRevisionInput{Path: entry.Path, ExpectedFileFingerprint: file.FileFingerprint, ExpectedEntryFingerprint: entry.FileFingerprint, WorkspaceVersion: current.WorkspaceVersion, View: WorkspaceView{ExpectedBaseSHA: base}}
		reject := func(bad WorkspaceSelectionRevisionInput) {
			t.Helper()
			if _, err := svc.GetWorkspaceSelectionFileRevision(t.Context(), "ao-1", bad); err == nil {
				t.Fatalf("accepted unavailable original: %+v", bad)
			}
		}
		input.Side = WorkspaceBlobBefore
		name := entry.Path
		if name == "new.txt" {
			name = "old.txt"
		}
		if data, ok := before[name]; ok {
			checkOriginal(t, svc, input, name, data)
		} else {
			reject(input)
		}
		input.Side = WorkspaceBlobAfter
		if data, ok := files[entry.Path]; ok && len(data) <= maxWorkspaceRevisionBytes {
			checkOriginal(t, svc, input, entry.Path, data)
		} else {
			reject(input)
		}
		if entry.Path == "README.md" {
			for _, mutate := range []func(*WorkspaceSelectionRevisionInput){
				func(p *WorkspaceSelectionRevisionInput) { p.Path = "../README.md" },
				func(p *WorkspaceSelectionRevisionInput) { p.Path = ".gitignore" },
				func(p *WorkspaceSelectionRevisionInput) { p.WorkspaceVersion = "" },
				func(p *WorkspaceSelectionRevisionInput) { p.ExpectedRevision = "stale" },
				func(p *WorkspaceSelectionRevisionInput) { p.ExpectedFileFingerprint = "stale" },
				func(p *WorkspaceSelectionRevisionInput) { p.ExpectedEntryFingerprint = "stale" },
				func(p *WorkspaceSelectionRevisionInput) { p.Side = "other" },
			} {
				bad := input
				mutate(&bad)
				reject(bad)
			}
		}
		if entry.Path == "long.txt" {
			if !file.ContentTruncated {
				t.Fatal("expected shortened preview")
			}
			writeWorkspaceFile(t, repo, entry.Path, long[:len(long)-1]+"y")
			reject(input)
		}
	}
}

func TestWorkspaceOriginalPinsAssociatedPRThroughAdvance(t *testing.T) {
	repo := newWorkspaceRepo(t)
	runGit(t, repo, "branch", "-M", "main")
	base := gitHead(t, repo)
	runGit(t, repo, "switch", "-c", "feature")
	tip := commitWorkspaceFile(t, repo, "README.md", "selected\r\n", "selected")
	newTip := commitWorkspaceFile(t, repo, "README.md", "new tip\n", "advance")
	runGit(t, repo, "switch", "main")
	writeWorkspaceFile(t, repo, "README.md", "dirty\n")
	runGit(t, repo, "remote", "add", "origin", "https://github.com/acme/repo.git")
	store := newFakeStore()
	store.sessions["ao-1"] = domain.SessionRecord{ID: "ao-1", Metadata: domain.SessionMetadata{WorkspacePath: repo}}
	pr := domain.PullRequest{Number: 42, URL: "https://github.com/acme/repo/pull/42", Provider: "github", Host: "github.com", Repo: "acme/repo", SourceBranch: "feature", TargetBranch: "main", BaseSHA: base, HeadSHA: newTip}
	store.prs["ao-1"] = []domain.PullRequest{pr}
	svc := &Service{store: store}
	in := WorkspaceSelectionRevisionInput{Snapshot: true, Path: "README.md", View: WorkspaceView{PRNumber: 42, SourceURL: pr.URL, ExpectedTipSHA: tip, ExpectedBaseSHA: base}}
	selection, err := svc.snapshotSelection(t.Context(), "ao-1", in)
	if err != nil {
		t.Fatal(err)
	}
	file, err := svc.GetWorkspaceSnapshotFile(t.Context(), "ao-1", in)
	if err != nil {
		t.Fatal(err)
	}
	in.ExpectedEntryFingerprint = selection.Files[0].FileFingerprint
	in.ExpectedFileFingerprint = file.FileFingerprint
	in.Side = WorkspaceBlobAfter
	checkOriginal(t, svc, in, in.Path, "selected\r\n")
	in.Side = WorkspaceBlobBefore
	checkOriginal(t, svc, in, in.Path, "hello\n")
	in.View.SourceURL += "0"
	if _, err := svc.GetWorkspaceSelectionFileRevision(t.Context(), "ao-1", in); err == nil {
		t.Fatal("accepted unrelated PR")
	}
}
