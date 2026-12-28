package workqueue

import (
	"context"
	"encoding/base64"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func queueActor(t *testing.T, st *sqlite.Store, in domain.SessionRecord) domain.SessionRecord {
	t.Helper()
	in.Kind = domain.KindWorker
	in.Mode = domain.SessionModeChat
	in.Metadata.WorkspacePath = t.TempDir()
	in.CreatedAt, in.UpdatedAt = time.Now(), time.Now()
	actor, err := st.CreateSession(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	if in.TaskAgentLocked || in.TaskAgentArchived {
		if err := st.SetTaskAgentState(t.Context(), actor.ID, in.TaskAgentLocked, in.TaskAgentArchived, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	return actor
}

func TestRaisedDraftKeepsDefaultsProvenanceAndHumanPromotion(t *testing.T) {
	s, st, rt := implementationFixture(t)
	actor := queueActor(t, st, domain.SessionRecord{ProjectID: "p", DisplayName: "Discovery agent"})
	category := "bug"
	in := AgentDraftInput{ClientRequestID: "agent-proposal", Title: "Fix reconnect", Description: "Keep the selected host on reconnect", Category: &category}
	item, err := s.Raise(t.Context(), "p", actor.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if !item.Draft || item.State != "pending" || item.Title != in.Title || item.Prompt != in.Description || item.Category != "bug" || item.LaneID != view(t, s).Lanes[0].ID || !reflect.DeepEqual(item.Settings, settingsFixture()) || item.RaisedByAgent == nil || item.RaisedByAgent.SessionID != actor.ID || item.RaisedByAgent.Name != "Discovery agent" {
		t.Fatalf("lost proposal: %+v", item)
	}
	// Retries must survive changes to the project's defaults.
	s.d.Defaults = func(context.Context, domain.ProjectRecord) (domain.WorkQueueSettings, error) {
		v := settingsFixture()
		v.AutoMerge = true
		return v, nil
	}
	retry, err := s.Raise(t.Context(), "p", actor.ID, in)
	if err != nil || retry.ID != item.ID || retry.Settings.AutoMerge {
		t.Fatal("retry changed saved intent", retry, err)
	}
	summary := view(t, s).Items[0]
	if !reflect.DeepEqual(summary.RaisedByAgent, item.RaisedByAgent) {
		t.Fatal("list lost provenance", summary)
	}
	start(t, s)
	sweep(t, s, 2)
	if rt.launches != 0 || len(rt.work) != 0 || read(t, s, item.ID).State != "pending" {
		t.Fatal("draft dispatched")
	}
	draft := false
	promoted, err := s.Edit(t.Context(), "p", item.ID, ItemInput{Title: item.Title, Prompt: item.Prompt, LaneID: item.LaneID, Draft: &draft, Revision: item.Revision})
	if err != nil || promoted.Draft || !reflect.DeepEqual(promoted.RaisedByAgent, item.RaisedByAgent) {
		t.Fatal("human edit lost provenance", promoted, err)
	}
	sweep(t, s, 1)
	if read(t, s, item.ID).State != "in_progress" {
		t.Fatal("promoted draft did not enter scheduling")
	}
}

func TestRaiseRejectsInvalidActorsAndCrossAgentRetries(t *testing.T) {
	s, st, _ := fixture(t)
	actor := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
	standalone := queueActor(t, st, domain.SessionRecord{})
	locked := queueActor(t, st, domain.SessionRecord{ProjectID: "p", TaskParentID: actor.ID, TaskAgentLocked: true})
	archived := queueActor(t, st, domain.SessionRecord{ProjectID: "p", TaskParentID: actor.ID, TaskAgentArchived: true})
	stopped := queueActor(t, st, domain.SessionRecord{ProjectID: "p", IsTerminated: true})
	in := AgentDraftInput{Title: "Test proposal", ClientRequestID: "proposal", Description: "A proposal"}
	for _, id := range []domain.SessionID{"", "missing", standalone.ID, locked.ID, archived.ID, stopped.ID} {
		if _, err := s.Raise(t.Context(), "p", id, in); err == nil {
			t.Fatalf("accepted actor %q", id)
		}
	}
	if _, err := s.Raise(t.Context(), "other-project", actor.ID, in); err == nil {
		t.Fatal("accepted other project")
	}
	item, err := s.Raise(t.Context(), "p", actor.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	other := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
	if _, err := s.Raise(t.Context(), "p", other.ID, in); err == nil {
		t.Fatal("retry by other actor succeeded")
	}
	in.Description = "Changed description"
	if _, err := s.Raise(t.Context(), "p", actor.ID, in); err == nil {
		t.Fatal("retry changed content")
	}
	in.ClientRequestID = "invalid-lane"
	in.LaneID = "missing"
	if _, err := s.Raise(t.Context(), "p", actor.ID, in); err == nil {
		t.Fatal("accepted invalid lane")
	}
	if item.RaisedByAgent.Name != string(actor.ID) {
		t.Fatal("missing identity fallback")
	}
}

func TestRaisedDraftRetainsAttachmentsAndOriginAfterSourceDeletion(t *testing.T) {
	s, st, _ := fixture(t)
	s.d.Attachments = attachmentstore.New(t.TempDir())
	actor := queueActor(t, st, domain.SessionRecord{ProjectID: "p", DisplayName: "Research agent"})
	content := []byte("Supporting evidence")
	files := []AttachmentInput{{Name: "evidence.txt", MimeType: "text/plain", Data: base64.StdEncoding.EncodeToString(content), Content: content, Ext: ".txt"}}
	item, err := s.Raise(t.Context(), "p", actor.ID, AgentDraftInput{Title: "Test proposal", ClientRequestID: "with-evidence", Description: "Repair reconnect", Attachments: &files})
	if err != nil || len(item.Attachments) != 1 {
		t.Fatal(item, err)
	}
	if err := sqlitetest.ArchiveTask(t.Context(), st, actor.ID); err != nil {
		t.Fatal(err)
	}
	if deleted, err := st.DeleteTerminatedSession(t.Context(), actor.ID); err != nil || !deleted {
		t.Fatal("source deletion", deleted, err)
	}
	saved := read(t, s, item.ID)
	if saved.RaisedByAgent == nil || saved.RaisedByAgent.SessionID != actor.ID || saved.RaisedByAgent.Name != "Research agent" {
		t.Fatal("origin lost after source deletion", saved)
	}
	file, _, err := s.d.Attachments.ForWorkQueue().Open(t.Context(), domain.SessionID(item.ID), saved.Attachments[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(file)
	_ = file.Close()
	if err != nil || string(data) != string(content) {
		t.Fatal("attachment lost", string(data), err)
	}
}

func TestRaiseRetryKeepsOriginalDefaultLaneAfterHumanMove(t *testing.T) {
	s, st, _ := fixture(t)
	actor := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
	in := AgentDraftInput{Title: "Test proposal", ClientRequestID: "default-lane", Description: "Proposal"}
	item, err := s.Raise(t.Context(), "p", actor.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	lane, err := s.AddLane(t.Context(), "p", "Review")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Move(t.Context(), "p", item.ID, lane.ID, "", "", item.Revision); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteLane(t.Context(), "p", item.LaneID); err != nil {
		t.Fatal(err)
	}
	retry, err := s.Raise(t.Context(), "p", actor.ID, in)
	if err != nil || retry.ID != item.ID || retry.LaneID != lane.ID {
		t.Fatal("retry changed human edit", retry, err)
	}
}

func TestRaiseRequiresTitle(t *testing.T) {
	s, st, _ := fixture(t)
	actor := queueActor(t, st, domain.SessionRecord{ProjectID: "p"})
	for _, title := range []string{"", "   "} {
		_, err := s.Raise(t.Context(), "p", actor.ID, AgentDraftInput{ClientRequestID: "blank-title", Title: title, Description: "A proposal"})
		if err == nil || !strings.Contains(err.Error(), "enter a work item title") {
			t.Fatalf("expected required title error, got %v", err)
		}
	}
}
