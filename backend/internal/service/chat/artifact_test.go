package chat_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/artifactversions"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/sessionartifacts"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

func artifactService(h *harness) *sessionsvc.Service {
	return sessionsvc.NewWithDeps(sessionsvc.Deps{Store: h.st, DataDir: h.rendersDir, ArtifactTracker: artifactversions.New(h.st, h.rendersDir, nil)})
}
func writeArtifact(t *testing.T, dir, rel string) string {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("<p>evidence</p>"), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}
func artifactRows(t *testing.T, h *harness) []domain.ConversationActivity {
	t.Helper()
	snapshot, err := h.st.LoadConversationSnapshot(t.Context(), h.ctrl.ConversationID())
	if err != nil {
		t.Fatal(err)
	}
	var rows []domain.ConversationActivity
	for _, a := range snapshot.Activities {
		var d struct {
			Event string `json:"event"`
		}
		if json.Unmarshal(a.Detail, &d) == nil && d.Event == "artifact" {
			rows = append(rows, a)
		}
	}
	return rows
}
func TestPresentArtifactsDurableRetry(t *testing.T) {
	h, _ := steerHarness(t)
	svc := artifactService(h)
	p := writeArtifact(t, sessionartifacts.Dir(h.rendersDir, testSession), "Before & after.html")
	input := domain.ArtifactPresentInput{Paths: []string{p}, Show: true, Title: "Comparison", RequestID: "same-request"}
	got, err := svc.PresentArtifacts(t.Context(), testSession, input)
	if err != nil || len(got.Artifacts) != 1 || got.Artifacts[0].Presentation != "inline" || got.Artifacts[0].Version != 1 {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	if !strings.HasPrefix(got.Artifacts[0].Href, "ao://sessions/") {
		t.Fatal(got)
	}
	// Reconstruct the service and remove the file: exact retries return persisted outcomes.
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	again, err := artifactService(h).PresentArtifacts(t.Context(), testSession, input)
	if err != nil || !reflect.DeepEqual(got, again) || len(artifactRows(t, h)) != 1 {
		t.Fatalf("retry=%+v err=%v", again, err)
	}
	input.Title = "Changed"
	if _, err := svc.PresentArtifacts(t.Context(), testSession, input); err == nil {
		t.Fatal("conflicting request accepted")
	}
}
func TestPresentArtifactsNoTurnAndRegistrationOnly(t *testing.T) {
	h := newHarness(t)
	svc := artifactService(h)
	writeArtifact(t, sessionartifacts.Dir(h.rendersDir, testSession), "page.html")
	for _, show := range []bool{false, true} {
		got, err := svc.PresentArtifacts(t.Context(), testSession, domain.ArtifactPresentInput{Paths: []string{"page.html"}, Show: show})
		if err != nil || len(got.Artifacts) != 1 || !got.Artifacts[0].Registered || got.Artifacts[0].Presentation != "panel_only" || got.Partial != show {
			t.Fatalf("got=%+v err=%v", got, err)
		}
	}
	if len(artifactRows(t, h)) != 0 {
		t.Fatal("invented turn")
	}
}
func TestPresentArtifactsValidatesAndReportsUnsupported(t *testing.T) {
	h, _ := steerHarness(t)
	svc := artifactService(h)
	dir := sessionartifacts.Dir(h.rendersDir, testSession)
	writeArtifact(t, dir, "notes.bin")
	p := writeArtifact(t, dir, "dependent.html")
	if err := os.WriteFile(p, []byte(`<img src="missing.png">`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"missing.html", "../escape.html"} {
		if _, err := svc.PresentArtifacts(t.Context(), testSession, domain.ArtifactPresentInput{Paths: []string{p}, Show: true}); err == nil {
			t.Fatalf("accepted %s", p)
		}
	}
	for _, p := range []string{"notes.bin", "dependent.html"} {
		got, err := svc.PresentArtifacts(t.Context(), testSession, domain.ArtifactPresentInput{Paths: []string{p}, Show: true})
		if err != nil || !got.Partial || got.Artifacts[0].Presentation != "unsupported" || !got.Artifacts[0].Registered {
			t.Fatalf("got=%+v err=%v", got, err)
		}
	}
}
func TestPresentArtifactsInterruptedReservationNeverMovesToAnotherTurn(t *testing.T) {
	h, provider := steerHarness(t)
	svc := artifactService(h)
	writeArtifact(t, sessionartifacts.Dir(h.rendersDir, testSession), "page.html")
	input := domain.ArtifactPresentInput{Paths: []string{"page.html"}, Show: true, RequestID: "interrupted"}
	raw, _ := json.Marshal(input)
	if _, err := h.st.ReserveArtifactOperation(t.Context(), testSession, input.RequestID, string(raw)); err != nil {
		t.Fatal(err)
	}
	// Simulate a crash after registration but before committing presentation.
	if _, err := svc.RegisterArtifacts(t.Context(), testSession, input.Paths); err != nil {
		t.Fatal(err)
	}
	provider.emit(ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: "provider-turn-1", TurnState: domain.TurnStateInterrupted})
	h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool {
		return len(s.Turns) == 1 && s.Turns[0].State == domain.TurnStateInterrupted
	})
	got, err := artifactService(h).PresentArtifacts(t.Context(), testSession, input)
	if err != nil || got.Artifacts[0].Presentation != "panel_only" || len(artifactRows(t, h)) != 0 {
		t.Fatalf("got=%+v err=%v", got, err)
	}
}
func TestRenderRegistrationFailurePreservesInlineRender(t *testing.T) {
	h, _ := steerHarness(t)
	h.svc.SetArtifactRegistrar(func(context.Context, domain.SessionID, domain.ArtifactPresentInput) (domain.ArtifactPresentResult, error) {
		return domain.ArtifactPresentResult{}, os.ErrPermission
	})
	got, err := h.svc.PublishRender(t.Context(), testSession, chatsvc.RenderInput{HTML: "<p>kept</p>", Title: "Kept", Artifact: true})
	if err != nil || got.RenderID == "" || got.ArtifactPath == "" || got.ArtifactError != "registration_failed" || got.Artifact.Registered {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	snapshot, err := h.st.LoadConversationSnapshot(t.Context(), h.ctrl.ConversationID())
	if err != nil || len(renderRows(snapshot)) != 1 {
		t.Fatalf("render lost: %v", err)
	}
}

func TestPresentArtifactsTerminalAndOversized(t *testing.T) {
	h := newHarness(t)
	svc := artifactService(h)
	dir := sessionartifacts.Dir(h.rendersDir, testSession)
	p := writeArtifact(t, dir, "large.html")
	if err := os.Truncate(p, artifactversions.MaxFileBytes+1); err != nil {
		t.Fatal(err)
	}
	got, err := svc.PresentArtifacts(t.Context(), testSession, domain.ArtifactPresentInput{Paths: []string{p}, Show: true})
	if err != nil || !got.Partial || got.Artifacts[0].Reason != "file_too_large" {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	rec, found, err := h.st.GetSession(t.Context(), testSession)
	if err != nil || !found {
		t.Fatal(err)
	}
	rec.Mode = domain.SessionModeTUI
	if err := h.st.UpdateSession(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	p = writeArtifact(t, dir, "page.html")
	got, err = svc.PresentArtifacts(t.Context(), testSession, domain.ArtifactPresentInput{Paths: []string{p}, Show: true})
	if err != nil || !got.Artifacts[0].Registered || got.Artifacts[0].Presentation != "panel_only" || len(artifactRows(t, h)) != 0 {
		t.Fatalf("got=%+v err=%v", got, err)
	}
}

func TestPublishRenderExactRetryAndRetainedRename(t *testing.T) {
	h, _ := steerHarness(t)
	input := chatsvc.RenderInput{HTML: "<p>evidence</p>", Title: "Evidence", Artifact: true, RequestID: "retry-render"}
	got, err := h.svc.PublishRender(t.Context(), testSession, input)
	if err != nil || !got.Artifact.Registered {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	again, err := h.svc.PublishRender(t.Context(), testSession, input)
	if err != nil || got != again {
		t.Fatalf("retry=%+v err=%v", again, err)
	}
	snapshot, err := h.st.LoadConversationSnapshot(t.Context(), h.ctrl.ConversationID())
	if err != nil || len(renderRows(snapshot)) != 1 {
		t.Fatalf("duplicate render: %v", err)
	}
	renamed := filepath.Join(filepath.Dir(got.ArtifactPath), "renamed.html")
	if err := os.Rename(got.ArtifactPath, renamed); err != nil {
		t.Fatal(err)
	}
	saved, err := h.svc.SaveRenderAsArtifact(t.Context(), testSession, got.RenderID, input.Title)
	if err != nil || !saved.Registered || saved.Reference.ArtifactID != got.Artifact.ArtifactID {
		t.Fatalf("saved=%+v err=%v", saved, err)
	}
	if _, err := os.Stat(got.ArtifactPath); !os.IsNotExist(err) {
		t.Fatalf("retry recreated old file: %v", err)
	}
	input.HTML = "<p>changed</p>"
	if _, err := h.svc.PublishRender(t.Context(), testSession, input); err == nil {
		t.Fatal("conflicting render request accepted")
	}
}

type artifactMetadataFailureStore struct {
	*store.Store
	fail bool
}

func (s *artifactMetadataFailureStore) ListSessionArtifactsForSessions(ctx context.Context, ids []domain.SessionID) (map[domain.SessionID][]domain.SessionArtifactRecord, error) {
	if s.fail {
		return nil, os.ErrPermission
	}
	return s.Store.ListSessionArtifactsForSessions(ctx, ids)
}

func TestPresentArtifactsMetadataFailureReturnsRegistrationAndRetries(t *testing.T) {
	h, _ := steerHarness(t)
	st := &artifactMetadataFailureStore{Store: h.st, fail: true}
	svc := sessionsvc.NewWithDeps(sessionsvc.Deps{Store: st, DataDir: h.rendersDir, ArtifactTracker: artifactversions.New(h.st, h.rendersDir, nil)})
	writeArtifact(t, sessionartifacts.Dir(h.rendersDir, testSession), "page.html")
	input := domain.ArtifactPresentInput{Paths: []string{"page.html"}, Show: true, RequestID: "metadata-retry"}
	got, err := svc.PresentArtifacts(t.Context(), testSession, input)
	if err == nil || !got.Partial || len(got.Registered) != 1 || len(artifactRows(t, h)) != 0 {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	st.fail = false
	got, err = svc.PresentArtifacts(t.Context(), testSession, input)
	if err != nil || got.Partial || len(artifactRows(t, h)) != 1 {
		t.Fatalf("retry=%+v err=%v", got, err)
	}
}

func TestPublishRenderCompletedRetentionCannotBeOverwritten(t *testing.T) {
	h, _ := steerHarness(t)
	input := chatsvc.RenderInput{HTML: "<p>evidence</p>", Title: "Evidence", Artifact: true, RequestID: "retention-winner"}
	want, err := h.svc.PublishRender(t.Context(), testSession, input)
	if err != nil || !want.Artifact.Registered {
		t.Fatalf("got=%+v err=%v", want, err)
	}
	// A request already in flight completes with a different transient result.
	loser := want
	loser.ArtifactError = "registration_failed"
	raw, _ := json.Marshal(loser)
	if err := h.st.CommitRenderOperation(t.Context(), testSession, "publish:"+input.RequestID, string(raw), domain.ConversationActivity{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := h.svc.PublishRender(t.Context(), testSession, input)
	if err != nil || got != want {
		t.Fatalf("overwrote durable outcome: got=%+v want=%+v err=%v", got, want, err)
	}
}

func TestLinkRetainedRenderPublishesChangeOnce(t *testing.T) {
	h, _ := steerHarness(t)
	ctx := t.Context()
	render, err := h.svc.PublishRender(ctx, testSession, chatsvc.RenderInput{HTML: "<p>keep me</p>", Title: "Evidence"})
	if err != nil {
		t.Fatal(err)
	}
	before, err := h.st.LoadConversationSnapshot(ctx, h.ctrl.ConversationID())
	if err != nil {
		t.Fatal(err)
	}
	initial := renderRows(before)[0]
	cursor, err := h.st.LatestSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ref := domain.ArtifactReference{ArtifactID: "kept-page", SessionID: testSession, Path: "Evidence.html", Registered: true, Version: 1}
	if err := h.st.LinkRenderArtifact(ctx, testSession, render.RenderID, ref); err != nil {
		t.Fatal(err)
	}
	events, err := h.st.EventsAfter(ctx, cursor, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("link emitted %d changes, want one conversation change: %+v", len(events), events)
	}
	var payload struct {
		ConversationID string `json:"conversationId"`
	}
	if err := json.Unmarshal([]byte(events[0].Payload), &payload); err != nil || payload.ConversationID != h.ctrl.ConversationID() {
		t.Fatalf("wrong conversation change: %+v, %v", events[0], err)
	}
	after, err := h.st.LoadConversationSnapshot(ctx, h.ctrl.ConversationID())
	if err != nil {
		t.Fatal(err)
	}
	linked := renderRows(after)[0]
	if linked.Revision != initial.Revision+1 || !linked.UpdatedAt.After(initial.UpdatedAt) || !strings.Contains(string(linked.Detail), `"artifactId":"kept-page"`) {
		t.Fatalf("activity not revised: before=%+v after=%+v", initial, linked)
	}
	cursor, err = h.st.LatestSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.st.LinkRenderArtifact(ctx, testSession, render.RenderID, ref); err != nil {
		t.Fatal(err)
	}
	events, err = h.st.EventsAfter(ctx, cursor, 100)
	if err != nil || len(events) != 0 {
		t.Fatalf("identical retry emitted changes: %+v, %v", events, err)
	}
	retried, err := h.st.LoadConversationSnapshot(ctx, h.ctrl.ConversationID())
	if err != nil || !reflect.DeepEqual(renderRows(retried)[0], linked) {
		t.Fatalf("identical retry mutated the activity: %v", err)
	}
}
