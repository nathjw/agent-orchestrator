package controllers_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	"github.com/stretchr/testify/require"
)

type imageQueueStore struct {
	workqueue.Store
	onRead func()
	item   domain.WorkQueueItem
	work   domain.CoordinationWork
}

func (s *imageQueueStore) GetWorkQueueItem(context.Context, string) (domain.WorkQueueItem, bool, error) {
	if s.onRead != nil {
		s.onRead()
	}
	return s.item, true, nil
}
func (s *imageQueueStore) GetCoordinationWork(context.Context, string) (domain.CoordinationWork, bool, error) {
	return s.work, true, nil
}

// Reconstruct the router every time. Neither the sending client nor its host
// process needs to be alive for a different paired reader.
func TestMobilePromptImages(t *testing.T) {
	dir := t.TempDir()
	store := attachmentstore.New(dir)
	sessions := newFakeSessionService()
	owner := domain.SessionRecord{ID: "lead", ProjectID: "lab", CreatedAt: time.Now(), Kind: domain.KindWorker}
	queue := &imageQueueStore{}
	chat := &fakeConversationService{snapshot: chatsvc.Snapshot{SessionID: owner.ID, Mode: "chat", Conversation: domain.ConversationRecord{ID: "chat", SessionID: owner.ID, ProjectID: "lab", LatestSequence: 1, ActiveBranchID: "branch"}}}
	request := func(path, body string, status int) string {
		t.Helper()
		sessions.sessions[owner.ID] = domain.Session{SessionRecord: owner}
		router := httpd.NewRouterWithControl(config.Config{DataDir: dir}, slog.New(slog.DiscardHandler), nil, httpd.APIDeps{Sessions: sessions, Conversations: chat, WorkQueue: workqueue.New(workqueue.Deps{Store: queue})}, httpd.ControlDeps{})
		w := httptest.NewRecorder()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		route := "/api/v1/sessions/" + string(owner.ID) + "/" + path
		if strings.HasPrefix(path, "reviews/") {
			route = "/api/v1/" + path
		}
		r := httptest.NewRequest(method, route, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, r)
		require.Equal(t, status, w.Code, w.Body.String())
		if strings.Contains(path, "/image?") {
			require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		}
		return w.Body.String()
	}
	read := func(options string) controllers.ConversationSnapshotResponse {
		t.Helper()
		var p controllers.ConversationSnapshotResponse
		require.NoError(t, json.Unmarshal([]byte(request("conversation?mobilePage=true&steerSummaries=true"+options, "", 200)), &p))
		return p
	}
	page := func() controllers.ConversationSnapshotResponse { return read("&promptFiles=true") }
	image := func(token string) string { return "conversation/image?sequence=1&token=" + token }
	const png = "\x89PNG\r\n\x1a\n"
	const name = "attachment-ab12cd34ef.png"
	sessions.stagedPaths = []string{".ao/attachments/" + name}
	const text = "Go\n\nAttached files (read these files in the workspace):\n- .ao/attachments/" + name
	msg := domain.ConversationMessage{ID: "user", Sequence: 1, Role: "user", Origin: "human", ClientMessageID: "send", Text: text}
	chat.snapshot.Messages = []domain.ConversationMessage{msg}
	require.Equal(t, text, page().Messages[0].Text)
	require.Empty(t, page().Messages[0].PromptFiles)
	stage := func(data string) string {
		t.Helper()
		require.NoError(t, store.PutCanonical(t.Context(), owner.ID, name, []byte(data)))
		body := fmt.Sprintf(`{"names":["Map.png"],"clientMessageId":"send","prompt":"Go","attachments":[{"mimeType":"image/png","data":"%s"}]}`, base64.StdEncoding.EncodeToString([]byte(data)))
		require.Contains(t, request("attachments", body, 201), `"bound":true`)
		row := page().Messages[0]
		require.Equal(t, "Go", row.Text)
		require.True(t, row.HasStoredText)
		require.Len(t, row.PromptFiles, 1)
		require.Equal(t, "Map.png", row.PromptFiles[0].Name)
		path := image(row.PromptFiles[0].Token)
		require.Equal(t, data, request(path, "", 200))
		return path
	}
	sent := stage(png + "A")
	attachment := func(token string) string { return "conversation/attachment?sequence=1&token=" + token }
	t.Run("restored queued documents", func(t *testing.T) {
		queued := msg
		queued.TurnID = "queued"
		var files []attachmentstore.PromptFile
		queued.Text = "Check"
		for i, data := range []string{"one", "two"} {
			leaf := fmt.Sprintf("attachment-%d.md", i+1)
			require.NoError(t, store.PutCanonical(t.Context(), owner.ID, leaf, []byte(data)))
			files = append(files, attachmentstore.Uploaded(".ao/attachments/"+leaf, "Notes.md", "text/markdown", ".md", []byte(data)))
		}
		queued.Text += "\n\nAttached files (read these files in the workspace):\n- " + files[0].Path + "\n- " + files[1].Path
		chat.snapshot.Messages[0] = queued
		defer func() { chat.snapshot.Messages[0] = msg }()
		require.Empty(t, page().Messages[0].PromptFiles)
		require.NoError(t, store.SavePrompt(t.Context(), owner, "send:send", queued.Text, files))
		projected := page().Messages[0].PromptFiles
		require.Len(t, projected, 2)
		for i, data := range []string{"one", "two"} {
			require.Equal(t, data, request(attachment(projected[i].Token), "", 200))
			request(image(projected[i].Token), "", 409)
		}
		path := attachment(projected[0].Token)
		request(path+"&path=notes.md", "", 400)
		chat.snapshot.Messages[0].Revision++
		request(path, "", 409)
		chat.snapshot.Messages = nil
		request(path, "", 409)
		chat.snapshot.Messages = []domain.ConversationMessage{msg}
	})
	request(sent+"&path=/etc/passwd", "", 400)
	// An old and a new phone can follow their respective body cursors
	// without changing the strict section query accepted by earlier hosts.
	saved := attachmentstore.Uploaded(sessions.stagedPaths[0], "Map.png", "image/png", ".png", []byte(png+"A"))
	for _, prose := range []string{"", strings.Repeat("x", 35000)} {
		full := strings.TrimPrefix(text, "Go\n\n")
		if prose != "" {
			full = prose + "\n\n" + full
		}
		require.NoError(t, store.SavePrompt(t.Context(), owner, "send:send", full, []attachmentstore.PromptFile{saved}))
		chat.snapshot.Messages[0].Text = full
		current, old := page().Messages[0], read("").Messages[0]
		require.True(t, current.HasStoredText)
		require.Empty(t, old.PromptFiles)
		if prose == "" {
			require.Empty(t, current.Text)
			require.Equal(t, full, old.Text)
			continue
		}
		for _, view := range []struct {
			row  controllers.ConversationMessageResponse
			want string
		}{{current, prose}, {old, full}} {
			require.NotNil(t, view.row.BodyRef)
			var section controllers.ConversationSectionResponse
			path := "conversation/section?sequence=1&offset=34999&token=" + view.row.BodyRef.Token
			require.NoError(t, json.Unmarshal([]byte(request(path, "", 200)), &section))
			require.Equal(t, view.want[34999:], section.Text)
		}
	}
	chat.snapshot.Messages[0] = msg
	for _, edit := range []func(*domain.ConversationMessage){
		func(m *domain.ConversationMessage) { m.Text = "edited " + text },
		func(m *domain.ConversationMessage) { m.Revision++ },
		func(m *domain.ConversationMessage) { m.ClientMessageID = "other" },
		func(m *domain.ConversationMessage) { m.Role = "assistant" },
	} {
		chat.snapshot.Messages[0] = msg
		edit(&chat.snapshot.Messages[0])
		require.Empty(t, page().Messages[0].PromptFiles)
		request(sent, "", 409)
	}
	chat.snapshot.Messages = []domain.ConversationMessage{msg}
	detail, _ := json.Marshal(map[string]string{"event": "steer", "origin": "human", "text": text, "clientMessageId": "send"})
	chat.snapshot.Activities = []domain.ConversationActivity{{Kind: domain.ActivityKindSystem, ID: "steered", Sequence: 2, Detail: detail}}
	steer := page().Activities[0]
	require.Len(t, steer.PromptFiles, 1)
	require.Equal(t, "Go", steer.Detail["text"])
	second := func(path string) string { return strings.Replace(path, "sequence=1", "sequence=2", 1) }
	steerPath := image(steer.PromptFiles[0].Token)
	require.Equal(t, png+"A", request(second(steerPath), "", 200))
	request(steerPath, "", 409)
	request(second(sent), "", 409)
	legacy := read("")
	require.Equal(t, text, legacy.Messages[0].Text)
	require.Equal(t, text, legacy.Activities[0].Detail["text"])
	require.Empty(t, legacy.Messages[0].PromptFiles)
	chat.snapshot.Activities = nil
	chat.snapshot.Messages = []domain.ConversationMessage{msg}
	chat.snapshot.Conversation.ActiveBranchID = "changed"
	request(sent, "", 409)
	chat.snapshot.Conversation.ActiveBranchID = "branch"
	// Inline delivery data is independently verifiable. A URI (including a
	// valid-looking staged path) must never enter the attachment reader.
	inline := msg
	inline.Text = ""
	inline.DeliveryContentJSON = fmt.Sprintf(`[{"type":"image","mimeType":"image/png","data":"%s"},{"type":"image","mimeType":"image/png","uri":"https://example.invalid/image.png"},{"type":"file_reference","fileReference":{"path":"notes.md","comment":"keep"}}]`, base64.StdEncoding.EncodeToString([]byte(png+"C")))
	chat.snapshot.Messages[0] = inline
	legacyInline := read("").Messages[0]
	require.Len(t, legacyInline.Content, 3)
	require.Empty(t, legacyInline.PromptFiles)
	native := page().Messages[0]
	require.Len(t, native.PromptFiles, 1)
	require.False(t, native.HasStoredText)
	require.Len(t, native.Content, 2)
	require.Equal(t, "keep", native.Content[1].FileReference.Comment)
	require.Equal(t, png+"C", request(image(native.PromptFiles[0].Token), "", 200))
	t.Run("reviewer inline only", func(t *testing.T) {
		chat.reviewSnapshot = chat.snapshot
		chat.reviewSnapshot.Conversation.Scope = domain.ConversationScopeReview
		chat.reviewSnapshot.Conversation.SessionID = ""
		chat.reviewSnapshot.Conversation.ReviewID = "panel"
		reviewMsg := inline
		reviewMsg.Text = text
		chat.reviewSnapshot.Messages = []domain.ConversationMessage{reviewMsg}
		var review controllers.ConversationSnapshotResponse
		require.NoError(t, json.Unmarshal([]byte(request("reviews/panel/conversation?mobilePage=true&promptFiles=true", "", 200)), &review))
		require.Len(t, review.Messages[0].PromptFiles, 1)
		path := attachment(review.Messages[0].PromptFiles[0].Token)
		require.Equal(t, png+"C", request(path+"&reviewId=panel", "", 200))
		request(path, "", 409)
		request(path+"&reviewId=other", "", 409)
	})
	for _, tc := range []struct {
		name, layout string
		ordinals     []int
		staged       bool
	}{
		{"alternating", "DIDI", []int{2, 4}, false},
		{"adjacent", "DIID", []int{2, 3}, false},
		{"broken between images", "DIBI", []int{2, 4}, false},
		{"staged then inline", "DI", []int{3}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			blocks := []map[string]string{{"type": "text", "text": "Context"}, {"type": "excerpt", "text": "Quote"}}
			var bodies []string
			for i, part := range tc.layout {
				block := map[string]string{"type": "file", "name": "Notes.txt"}
				if part != 'D' {
					data := "broken"
					if part == 'I' {
						data = fmt.Sprintf("%s%d", png, i)
						bodies = append(bodies, data)
					}
					block = map[string]string{"type": "image", "name": "Map.png", "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString([]byte(data))}
				}
				blocks = append(blocks, block)
			}
			raw, err := json.Marshal(blocks)
			require.NoError(t, err)
			m := msg
			if !tc.staged {
				m.Text = ""
			}
			m.DeliveryContentJSON = string(raw)
			chat.snapshot.Messages[0] = m
			old := read("").Messages[0]
			require.Empty(t, old.PromptFiles)
			require.Len(t, old.Content, len(tc.layout)+1)
			row := page().Messages[0]
			require.Len(t, row.Content, len(old.Content)-len(bodies))
			require.Equal(t, "Quote", row.Content[0].Text)
			files := row.PromptFiles
			if tc.staged {
				require.NotEmpty(t, files)
				require.Zero(t, files[0].Ordinal)
				files = files[1:]
			}
			require.Len(t, files, len(tc.ordinals))
			for i, file := range files {
				require.Equal(t, tc.ordinals[i], file.Ordinal)
				require.Equal(t, "Map.png", file.Name)
				require.Equal(t, bodies[i], request(image(file.Token), "", 200))
			}
		})
	}
	t.Run("oversized reference before inline image", func(t *testing.T) {
		selection := strings.Repeat("x", 20<<10)
		content := fmt.Sprintf(`[{"type":"excerpt","text":"Quote"},{"type":"file_reference","fileReference":{"path":"Brief.md","markdown":{"text":%q,"rawText":%q}}},{"type":"image","name":"Map.png","mimeType":"image/png","data":%q}]`,
			selection, selection, base64.StdEncoding.EncodeToString([]byte(png+"D")))
		edited := inline
		edited.Revision, edited.TurnID, edited.DeliveryContentJSON = 1, "queued", content
		chat.snapshot.Messages[0] = edited
		detail := fmt.Sprintf(`{"event":"steer","origin":"human","sourceTurnId":"queued","content":%s}`, content)
		chat.snapshot.Activities = []domain.ConversationActivity{{Kind: domain.ActivityKindSystem, ID: "accepted", Sequence: 2, Detail: json.RawMessage(detail)}}
		t.Cleanup(func() { chat.snapshot.Activities = nil })

		p := page()
		row, steer := p.Messages[0], p.Activities[0]
		require.True(t, row.DesktopDetails)
		require.False(t, row.EditAvailable)
		require.Empty(t, row.Text)
		require.Len(t, row.PromptFiles, 1)
		require.Equal(t, 2, row.PromptFiles[0].Ordinal)
		require.NotNil(t, row.MetadataRef)
		require.NotNil(t, steer.MetadataRef)
		want := []controllers.ConversationContentSummaryResponse{{Type: "excerpt", Text: "Quote"}, {Type: "file_reference", Name: "Brief.md"}}
		require.Equal(t, want, row.Content)
		require.True(t, steer.DesktopDetails)
		require.Equal(t, want, steer.Content)
		require.Len(t, steer.PromptFiles, 1)
		require.Equal(t, 2, steer.PromptFiles[0].Ordinal)
		require.Equal(t, png+"D", request(image(row.PromptFiles[0].Token), "", 200))
		require.Equal(t, png+"D", request(second(image(steer.PromptFiles[0].Token)), "", 200))

		// A large trailing resource must still count, but never duplicate its
		// contents or leave an image by itself if the labels exceed the budget.
		resource := fmt.Sprintf(`,{"type":"resource","name":%q,"uri":"file:///notes"}`, selection)
		chat.snapshot.Messages[0].DeliveryContentJSON = strings.TrimSuffix(content, "]") + resource + "]"
		row = page().Messages[0]
		require.Equal(t, append(want, controllers.ConversationContentSummaryResponse{Type: "file", Name: "Attachment"}), row.Content)
		require.Equal(t, 2, row.PromptFiles[0].Ordinal)
		chat.snapshot.Messages[0].DeliveryContentJSON = strings.TrimSuffix(content, "]") + strings.Repeat(`,{"type":"resource","name":"notes","uri":"file:///notes"}`, 1200) + "]"
		row = page().Messages[0]
		require.True(t, row.DesktopDetails)
		require.Empty(t, row.Content)
		require.Empty(t, row.PromptFiles)
	})
	chat.snapshot.Messages[0] = msg
	owner.ID = "other"
	chat.snapshot.SessionID, chat.snapshot.Conversation.SessionID = owner.ID, owner.ID
	owner.ProjectID, chat.snapshot.Conversation.ProjectID = "", ""
	other := stage(png + "B")
	require.NotEqual(t, sent, other)
	request(sent, "", 409)
	owner.CreatedAt = owner.CreatedAt.Add(time.Second)
	request(other, "", 409)

	owner.ProjectID, chat.snapshot.Conversation.ProjectID = "lab", "lab"
	item := &queue.item
	*item = domain.WorkQueueItem{ID: "item", CreatedAt: time.Now(), Revision: 4, LeadSessionID: owner.ID, ProjectID: "lab", OrchestratorID: "boss", State: "completed", Prompt: "Design"}
	prompt := "Design\n\nSaved workflow\n\nAttached files (read these files in the workspace for context):"
	large := png + strings.Repeat("x", (16<<20)+1-len(png))
	for i, data := range []string{"<html>", png + "1", large} {
		ext, mime := ".png", "image/png"
		if i == 0 {
			ext, mime = ".html", "text/html"
		}
		filename := fmt.Sprintf("attachment-%d%s", i+1, ext)
		prompt += "\n- .ao/attachments/" + filename
		item.Attachments = append(item.Attachments, attachmentstore.Uploaded(filename, "Map"+ext, mime, ext, []byte(data)).Saved)
		if i != 1 {
			require.NoError(t, store.PutCanonical(t.Context(), owner.ID, filename, []byte(data)))
		}
	}
	key := domain.WorkQueueLeadRequestID(item.ID)
	payload, _ := json.Marshal(coordination.Input{RequestID: key, Message: prompt, Spawn: &coordination.SpawnSpec{Prompt: prompt, ProjectID: "lab"}})
	queue.work = domain.CoordinationWork{ID: key, CallerSessionID: "boss", Operation: "spawn", TargetSessionID: owner.ID, RequestHash: fmt.Sprintf("%x", sha256.Sum256(payload)), PayloadJSON: string(payload)}
	owner.ClientRequestID, owner.ClientRequestHash = domain.CoordinationWorkDeliveryID(key), queue.work.RequestHash
	msg.Text, msg.ClientMessageID, msg.Origin = prompt, owner.ClientRequestID, "automation"
	msg.MessageMetadata = &domain.MessageMetadata{Version: 1, SourceKind: domain.MessageSourceQueue, WorkItemID: item.ID, RequestID: key, Intent: domain.MessageIntentTaskStartRequest}
	chat.snapshot.Messages[0] = msg
	row := page().Messages[0]
	require.Equal(t, "Design\n\nSaved workflow", row.Text)
	require.Len(t, row.PromptFiles, 3)
	// Recording provider acceptance bumps the queue notice revision without
	// editing the assignment. Reissue the files under the new revision only.
	pending := attachment(row.PromptFiles[0].Token)
	accepted := time.Now().UTC()
	msg.Revision++
	msg.UpdatedAt = accepted
	chat.snapshot.Messages[0] = msg
	require.Empty(t, page().Messages[0].PromptFiles, "a revision without a receipt is not a verified opening")
	msg.Presentation = &domain.MessagePresentation{Version: 1, Direction: "incoming", Metadata: msg.MessageMetadata,
		Source:   domain.MessagePresentationReference{Kind: "conversation_message", ID: msg.ID},
		Text:     domain.MessagePresentationReference{Kind: "conversation_message", ID: msg.ID, Field: "text"},
		Delivery: domain.MessageDelivery{State: "processed", Evidence: "provider_input_receipt", ProcessedAt: &accepted}}
	chat.snapshot.Messages[0] = msg
	request(pending, "", 409)
	row = page().Messages[0]
	require.Equal(t, "Design\n\nSaved workflow", row.Text)
	require.Len(t, row.PromptFiles, 3)
	require.True(t, row.PromptFiles[2].Opening)
	require.NotNil(t, row.Presentation)
	require.Equal(t, "processed", row.Presentation.Delivery.State)
	chat.snapshot.Messages[0].Text = "Edited " + prompt
	require.Empty(t, page().Messages[0].PromptFiles)
	chat.snapshot.Messages[0] = msg
	chat.snapshot.Messages[0].Revision++
	require.Empty(t, page().Messages[0].PromptFiles)
	chat.snapshot.Messages[0] = msg
	require.Equal(t, "<html>", request(attachment(row.PromptFiles[0].Token), "", 200))
	request(image(row.PromptFiles[0].Token), "", 409)
	request(image(row.PromptFiles[1].Token), "", 404)
	third := image(row.PromptFiles[2].Token)
	require.True(t, large == request(third, "", 200))
	// The second ownership lookup runs after OpenPreview verifies the bytes.
	f, err := os.OpenFile(filepath.Join(dir, "attachments", string(owner.ID), "attachment-3.png"), os.O_WRONLY, 0)
	require.NoError(t, err)
	reads := 0
	var changeErr error
	queue.onRead = func() {
		reads++
		if reads == 2 {
			_, changeErr = f.WriteAt([]byte("!"), 0)
		}
	}
	require.Contains(t, request(third, "", 409), "CHAT_IMAGE_CHANGED")
	queue.onRead = nil
	require.NoError(t, changeErr)
	_, err = f.WriteAt([]byte(png), 0)
	require.NoError(t, f.Close())
	require.NoError(t, err)
	item.Revision++
	request(third, "", 409)
	item.Attachments[2] = item.Attachments[1]
	request(image(page().Messages[0].PromptFiles[2].Token), "", 409)
	item.Draft = true
	require.Equal(t, prompt, page().Messages[0].Text)
	item.Draft = false
	queue.work.TargetSessionID = "elsewhere"
	require.Empty(t, page().Messages[0].PromptFiles)
}
