//go:build ao_local

package session

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type recordedChangeStore struct {
	*fakeStore
	path  string
	owner domain.SessionID
	edit  domain.ConversationActivity
}

func (s *recordedChangeStore) SessionRecordedFileChange(_ context.Context, id domain.SessionID, path string) (domain.ConversationActivity, bool, error) {
	edit := s.edit
	edit.Detail, _ = json.Marshal(map[string]any{"files": []json.RawMessage{s.edit.Detail}})
	return edit, id == s.owner && path == s.path, nil
}

func recordedChangeFixture(t *testing.T) (*Service, *recordedChangeStore) {
	t.Helper()
	svc, _, _ := resolveFixture(t)
	st := &recordedChangeStore{fakeStore: svc.store.(*fakeStore), path: filepath.Join(t.TempDir(), "outside.txt"), owner: "ao-1"}
	rec := st.sessions["ao-1"]
	rec.Kind = domain.KindWorker
	st.sessions["ao-1"] = rec
	st.edit = domain.ConversationActivity{ID: "edit-1", UpdatedAt: time.Now().UTC(), Detail: []byte(`{"status":"modified","oldText":"before\n","newText":"saved edit\n","patch":"@@ -1 +1 @@\n-before\n+saved edit\n","additions":1,"deletions":1}`)}
	var file map[string]any
	_ = json.Unmarshal(st.edit.Detail, &file)
	file["path"] = st.path
	st.edit.Detail, _ = json.Marshal(file)
	svc.store = st
	return svc, st
}

func TestStandaloneRecordedChangeReadsSnapshotsWithoutOpeningTheHostFile(t *testing.T) {
	svc, st := recordedChangeFixture(t)
	if err := os.WriteFile(st.path, []byte("host contents must never be returned"), 0o600); err != nil {
		t.Fatal(err)
	}
	resolution, err := svc.ResolveWorkspacePath(t.Context(), "ao-1", st.path)
	if err != nil || resolution.Kind != WorkspacePathKindRecorded || resolution.Path != st.path {
		t.Fatalf("resolution = %+v, %v", resolution, err)
	}
	detail, err := svc.GetWorkspaceFile(t.Context(), "ao-1", st.path, "")
	if err != nil || detail.Content != "saved edit\n" || detail.Editable || !detail.Historical || !strings.Contains(detail.Diff, "+saved edit") {
		t.Fatalf("detail = %+v, %v", detail, err)
	}
	for _, side := range []WorkspaceFileBlobSide{WorkspaceBlobBefore, WorkspaceBlobAfter} {
		revision, err := svc.GetWorkspaceFileRevision(t.Context(), "ao-1", st.path, WorkspaceDiffCombined, side, detail.WorkspaceVersion, "")
		want := "before\n"
		if side == WorkspaceBlobAfter {
			want = "saved edit\n"
		}
		if err != nil || revision.Content != want || !revision.Exists {
			t.Fatalf("revision = %+v, %v", revision, err)
		}
	}
	// The saved edit remains inspectable even after the host path disappears.
	if err := os.Remove(st.path); err != nil {
		t.Fatal(err)
	}
	detail, err = svc.GetWorkspaceFile(t.Context(), "ao-1", st.path, "")
	if err != nil || detail.Content != "saved edit\n" {
		t.Fatalf("retained snapshot = %+v, %v", detail, err)
	}
	_, err = svc.UpdateWorkspaceFile(t.Context(), "ao-1", UpdateWorkspaceFileInput{Path: st.path, Content: "must not write"})
	assertAPIErrorCode(t, err, "INVALID_WORKSPACE_PATH")
	_, err = svc.GetWorkspaceFileBlob(t.Context(), "ao-1", st.path, WorkspaceBlobAfter)
	if err == nil {
		t.Fatal("recorded change granted a host blob read")
	}
}

func TestStandaloneRecordedChangeRejectsUnobservedPathsAndOtherSessionKinds(t *testing.T) {
	svc, st := recordedChangeFixture(t)
	for _, path := range []string{filepath.Join(filepath.Dir(st.path), "other.txt"), "/etc/passwd"} {
		resolution, err := svc.ResolveWorkspacePath(t.Context(), "ao-1", path)
		if err != nil || resolution.Kind != WorkspacePathKindOutside {
			t.Fatalf("unobserved = %+v, %v", resolution, err)
		}
		if _, err := svc.GetWorkspaceFile(t.Context(), "ao-1", path, ""); err == nil {
			t.Fatalf("read unobserved path %s", path)
		}
	}
	rec := st.sessions["ao-1"]
	rec.ProjectID = "project"
	st.sessions["ao-1"] = rec
	resolution, err := svc.ResolveWorkspacePath(t.Context(), "ao-1", st.path)
	if err != nil || resolution.Kind != WorkspacePathKindOutside {
		t.Fatalf("project scope = %+v, %v", resolution, err)
	}
}

func TestStandaloneRecordedChangeBoundsTextAndFencesNewerEdits(t *testing.T) {
	svc, st := recordedChangeFixture(t)
	detail, err := svc.GetWorkspaceFile(t.Context(), "ao-1", st.path, "")
	if err != nil {
		t.Fatal(err)
	}
	st.edit.UpdatedAt = st.edit.UpdatedAt.Add(time.Second)
	_, err = svc.GetWorkspaceFileRevision(t.Context(), "ao-1", st.path, WorkspaceDiffCombined, WorkspaceBlobAfter, detail.WorkspaceVersion, "")
	assertAPIErrorCode(t, err, "WORKSPACE_SNAPSHOT_STALE")
	large := strings.Repeat("a", maxWorkspaceFileBytes+10)
	st.edit.Detail, _ = json.Marshal(map[string]any{"path": st.path, "newText": large, "patch": strings.Repeat("p", maxWorkspaceDiffBytes+10)})
	detail, err = svc.GetWorkspaceFile(t.Context(), "ao-1", st.path, "")
	if err != nil || !detail.ContentTruncated || !detail.DiffTruncated || len(detail.Content) > maxWorkspaceFileBytes || len(detail.Diff) > maxWorkspaceDiffBytes {
		t.Fatalf("unbounded detail: size=%d diff=%d truncated=%v/%v error=%v", len(detail.Content), len(detail.Diff), detail.ContentTruncated, detail.DiffTruncated, err)
	}
}

func TestStandaloneAgentRecordedChangeStaysAttributedToItsOwner(t *testing.T) {
	svc, st := recordedChangeFixture(t)
	child := st.sessions["ao-1"]
	child.ID, child.Kind, child.TaskParentID = "ao-child", domain.KindTaskAgent, "ao-1"
	st.sessions[child.ID], st.owner = child, child.ID
	sibling := child
	sibling.ID = "ao-sibling"
	st.sessions[sibling.ID] = sibling
	if err := os.WriteFile(st.path, []byte("never return the live host file"), 0o600); err != nil {
		t.Fatal(err)
	}
	resolution, err := svc.ResolveWorkspacePath(t.Context(), child.ID, st.path)
	if err != nil || resolution.Kind != WorkspacePathKindRecorded || resolution.SessionID != child.ID {
		t.Fatalf("child resolution = %+v, %v", resolution, err)
	}
	detail, err := svc.GetWorkspaceFile(t.Context(), child.ID, st.path, "")
	if err != nil || detail.Content != "saved edit\n" || detail.SessionID != child.ID || detail.Editable || !detail.Historical {
		t.Fatalf("child recorded snapshot = %+v, %v", detail, err)
	}
	for _, id := range []domain.SessionID{"ao-1", sibling.ID} {
		resolution, err := svc.ResolveWorkspacePath(t.Context(), id, st.path)
		if err != nil || resolution.Kind != WorkspacePathKindOutside {
			t.Fatalf("%s borrowed another tab's edit: %+v, %v", id, resolution, err)
		}
		if _, err := svc.GetWorkspaceFile(t.Context(), id, st.path, ""); err == nil {
			t.Fatalf("%s could read a child-owned snapshot", id)
		}
	}
	if _, err := svc.GetWorkspaceFileBlob(t.Context(), child.ID, st.path, WorkspaceBlobAfter); err == nil {
		t.Fatal("child recorded edit granted a live host blob")
	}
	_, err = svc.UpdateWorkspaceFile(t.Context(), child.ID, UpdateWorkspaceFileInput{Path: st.path, Content: "must not write"})
	assertAPIErrorCode(t, err, "INVALID_WORKSPACE_PATH")
	st.edit.UpdatedAt = st.edit.UpdatedAt.Add(time.Second)
	_, err = svc.GetWorkspaceFileRevision(t.Context(), child.ID, st.path, WorkspaceDiffCombined, WorkspaceBlobAfter, detail.WorkspaceVersion, "")
	assertAPIErrorCode(t, err, "WORKSPACE_SNAPSHOT_STALE")
}
