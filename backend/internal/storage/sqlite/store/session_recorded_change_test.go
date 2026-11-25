package store_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestRecordedFileChangeIsCompletedAndAttributedToTheExactSessionAndPath(t *testing.T) {
	s, session, conversation := conversationFixture(t)
	ctx := t.Context()
	created, err := s.AppendUserMessage(ctx, conversation, session, "gen-1", domain.ConversationMessage{ID: "prompt", Text: "edit", Origin: domain.MessageOriginHuman}, "turn", histClock)
	if err != nil || !created {
		t.Fatalf("append: %v %v", created, err)
	}
	if err := s.BindTurnToProvider(ctx, "turn", "native-turn", histClock); err != nil {
		t.Fatal(err)
	}
	for i, status := range []domain.ActivityStatus{domain.ActivityStatusCompleted, domain.ActivityStatusFailed, domain.ActivityStatusRunning} {
		payload, _ := json.Marshal(map[string]any{"files": []any{map[string]any{"path": "/data/project/file.txt", "newText": string(status)}}})
		err := s.UpsertActivity(ctx, conversation, "native-turn", domain.ConversationActivity{
			ID: string(status), ProviderItemID: string(status), Kind: domain.ActivityKindFileChange, Status: status, Detail: payload,
		}, histClock.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
	}
	// Text which merely mentions a path cannot impersonate a structured edit.
	for i, payload := range []string{
		`{"files":[{"path":"/data/other.txt","newText":"{\"path\":\"/data/project/file.txt\"}"}]}`,
		`{"files":"not an array"}`,
		`{"files":`,
	} {
		name := time.Duration(i).String()
		if err := s.UpsertActivity(ctx, conversation, "native-turn", domain.ConversationActivity{ID: "bad-" + name, ProviderItemID: "bad-" + name, Kind: domain.ActivityKindFileChange, Status: domain.ActivityStatusCompleted, Detail: []byte(payload)}, histClock.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	activity, found, err := s.SessionRecordedFileChange(ctx, session, "/data/project/file.txt")
	if err != nil || !found || activity.ID != "completed" {
		t.Fatalf("recorded = %+v, %v, %v", activity, found, err)
	}
	escapedPath := "/data/quote \" & é.txt"
	payload, _ := json.Marshal(map[string]any{"files": []any{map[string]any{"path": escapedPath, "newText": "retained"}}})
	if err := s.UpsertActivity(ctx, conversation, "native-turn", domain.ConversationActivity{ID: "escaped", ProviderItemID: "escaped", Kind: domain.ActivityKindFileChange, Status: domain.ActivityStatusCompleted, Detail: payload}, histClock.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if edit, found, err := s.SessionRecordedFileChange(ctx, session, escapedPath); err != nil || !found || edit.ID != "escaped" {
		t.Fatalf("escaped path = %+v, %v, %v", edit, found, err)
	}
	for _, candidate := range []struct {
		session domain.SessionID
		path    string
	}{
		{"other-session", "/data/project/file.txt"},
		{session, "/data/project/file.txt-sibling"},
		{session, "/etc/passwd"},
	} {
		_, found, err := s.SessionRecordedFileChange(ctx, candidate.session, candidate.path)
		if err != nil || found {
			t.Fatalf("unattributed candidate %+v: found=%v error=%v", candidate, found, err)
		}
	}
}
