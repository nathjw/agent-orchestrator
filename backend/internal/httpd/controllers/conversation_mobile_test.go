package controllers_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
)

func (f *fakeConversationService) SnapshotPage(_ context.Context, _ domain.SessionID, before, _, _ int64) (chatsvc.Snapshot, error) {
	p := f.snapshot
	for before > 0 && len(p.Messages) > 0 && p.Messages[len(p.Messages)-1].Sequence >= before {
		p.Messages = p.Messages[:len(p.Messages)-1]
	}
	for before > 0 && len(p.Activities) > 0 && p.Activities[len(p.Activities)-1].Sequence >= before {
		p.Activities = p.Activities[:len(p.Activities)-1]
	}
	return p, nil
}

func TestMobileConversation(t *testing.T) {
	huge := strings.Repeat("🧭\u2028<&\n", 70000)
	text := "Head\n\n" + strings.Repeat("界", 14000) + "\n\n[map](https://example.invalid)"
	detail, _ := json.Marshal(map[string]any{"input": huge, "interactionToken": "private"})
	snapshot := chatsvc.Snapshot{
		SessionID: "task", Mode: "chat", Controller: "busy",
		Conversation: domain.ConversationRecord{ID: "chat", ActiveBranchID: "branch", LatestSequence: 5, ProviderTitle: huge},
		Turns:        []domain.ConversationTurn{{ID: "live", State: "running", ErrorMessage: huge, ProviderTurnID: "provider"}},
		Messages:     []domain.ConversationMessage{{ID: "one", Role: "assistant", Revision: 1, Sequence: 1, Text: text}, {ID: "queued", Role: "user", Sequence: 2, Text: huge, ClientMessageID: "receipt"}},
		Activities: []domain.ConversationActivity{
			{ID: "tool", Sequence: 3, Kind: "mcp_tool", Detail: detail},
			{ID: "run", Sequence: 4, Kind: "command", Detail: []byte(`{"command":"npm test"}`), CommandOutput: huge, CommandOutputTruncated: true},
			{ID: "gate", Sequence: 5, Kind: "approval", RequestID: "gate", Status: "pending", Detail: detail},
		},
	}
	fake := &fakeConversationService{snapshot: snapshot, reviewSnapshot: snapshot}
	srv := conversationTestServer(t, fake)
	get := func(path string, status int, value any) int {
		t.Helper()
		resp, err := http.Get(srv.URL + "/api/v1/" + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != status || value != nil && json.Unmarshal(b, value) != nil {
			t.Fatalf("status %d, bytes %d, err %v", resp.StatusCode, len(b), err)
		}
		return len(b)
	}
	base := "sessions/task/conversation"
	legacy := get(base+"?limit=1&outputLimit=1024", 200, nil)
	if legacy < 524289 {
		t.Fatal("fixture did not exceed session cap")
	}
	for _, route := range []string{base, "reviews/panel/conversation"} {
		var p controllers.ConversationSnapshotResponse
		n := get(route+"?mobilePage=true&limit=12&steerSummaries=true", 200, &p)
		t.Logf("%s legacy session bytes=%d compact bytes=%d", route, legacy, n)
		if n > 192<<10 || !p.MobilePage || !p.DesktopDetails || p.ActiveBranchID != "branch" || p.Turns[0].ProviderTurnID != "provider" ||
			len(p.Messages) != 2 || p.Messages[1].ClientMessageID != "receipt" || p.Messages[1].BodyRef == nil || len(p.Activities) != 3 {
			t.Fatal("missing identity or receipt")
		}
		a := p.Activities
		if a[0].BodyRef.Format != "details" || !a[1].BodyRef.Truncated || a[1].Detail["command"] != "npm test" || !a[2].DesktopDetails || a[2].RequestID != "gate" || len(a[2].Detail) != 0 {
			t.Fatal("activity context")
		}
		var output controllers.ConversationSectionResponse
		get(route+"/section?sequence=4&offset=0&token="+a[1].BodyRef.Token, 200, &output)
		if !strings.HasPrefix(huge, output.Text) || len(output.Text) == 0 {
			t.Fatal("output mismatch")
		}
		var tool controllers.ConversationSectionResponse
		get(route+"/section?sequence=3&offset=0&token="+a[0].BodyRef.Token, 200, &tool)
		if !strings.Contains(tool.Text, "input") || strings.Contains(tool.Text, "interactionToken") {
			t.Fatal("tool detail did not use the sanitized snapshot")
		}
		ref := p.Messages[0].BodyRef
		var joined strings.Builder
		path := route + "/section?sequence=1&token=" + ref.Token
		for joined.Len() < ref.Bytes {
			var part controllers.ConversationSectionResponse
			n := get(fmt.Sprintf("%s&offset=%d", path, joined.Len()), 200, &part)
			if n > 100000 || part.Token != ref.Token || part.Offset != joined.Len() || len(part.Text) == 0 || !utf8.ValidString(part.Text) {
				t.Fatal("invalid section")
			}
			joined.WriteString(part.Text)
			if part.Next != joined.Len() {
				t.Fatal("cursor")
			}
		}
		if joined.String() != text {
			t.Fatal("not lossless")
		}
		get(path+"&offset=7", 409, nil)
		if route != base {
			get(base+"/section?sequence=1&offset=0&token="+ref.Token, 409, nil)
		}
	}
	var p controllers.ConversationSnapshotResponse
	get(base+"?mobilePage=true", 200, &p)
	snapshot.Messages = append([]domain.ConversationMessage(nil), snapshot.Messages...)
	snapshot.Messages[0].Revision++
	srv = conversationTestServer(t, &fakeConversationService{snapshot: snapshot})
	get(base+"/section?sequence=1&offset=0&token="+p.Messages[0].BodyRef.Token, 409, nil)
	get(base+"?mobilePage=true", 200, &p)
	snapshot.Conversation.ActiveBranchID = "other"
	srv = conversationTestServer(t, &fakeConversationService{snapshot: snapshot})
	get(base+"/section?sequence=1&offset=0&token="+p.Messages[0].BodyRef.Token, 409, nil)
}

func TestMobileConversationPageCursor(t *testing.T) {
	snapshot := chatsvc.Snapshot{SessionID: "task", Mode: "chat"}
	for i := 1; i <= 25; i++ {
		snapshot.Messages = append(snapshot.Messages, domain.ConversationMessage{ID: fmt.Sprint(i), Sequence: int64(i), Text: strings.Repeat("<", 5000)})
	}
	srv := conversationTestServer(t, &fakeConversationService{snapshot: snapshot})
	before := int64(26)
	for before > 1 {
		resp, err := http.Get(fmt.Sprintf("%s/api/v1/sessions/task/conversation?mobilePage=true&beforeSequence=%d", srv.URL, before))
		if err != nil {
			t.Fatal(err)
		}
		var p controllers.ConversationSnapshotResponse
		err = json.NewDecoder(resp.Body).Decode(&p)
		resp.Body.Close()
		if err != nil || len(p.Messages) == 0 || p.OldestSequence != before-int64(len(p.Messages)) || p.HasMoreBefore != (p.OldestSequence > 1) {
			t.Fatal("invalid continuation")
		}
		for i, m := range p.Messages {
			if m.Sequence != p.OldestSequence+int64(i) || m.BodyRef != nil {
				t.Fatal("gap or unnecessary excerpt")
			}
		}
		before = p.OldestSequence
	}
}

func TestMobileSteerProvenance(t *testing.T) {
	text := "Orchestrator review feedback (v1):\n" + strings.Repeat("界", 12000)
	snapshot := chatsvc.Snapshot{SessionID: "task", Mode: "chat"}
	for i, extra := range []string{"", `,"textTruncated":true`, `,"outputMayBePartial":true`, `,"senderSessionId":"other"`, `,"senderProjectId":"other"`,
		`,"senderDisplayName":"Other"`, `,"messageMetadata":{"sender":{}}`, `,"authoredByUser":true`} {
		detail := fmt.Sprintf(`{"event":"steer","origin":"automation","text":%q%s}`, text, extra)
		snapshot.Activities = append(snapshot.Activities, domain.ConversationActivity{
			ID: fmt.Sprint(i), Sequence: int64(i + 1), Kind: "system", Detail: []byte(detail),
		})
	}
	srv := conversationTestServer(t, &fakeConversationService{snapshot: snapshot})
	resp, err := http.Get(srv.URL + "/api/v1/sessions/task/conversation?mobilePage=true&limit=12")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var page controllers.ConversationSnapshotResponse
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil || len(page.Activities) != len(snapshot.Activities) {
		t.Fatalf("mobile page: %v (%d)", err, resp.StatusCode)
	}
	for i, a := range page.Activities {
		prefix, ok := a.Detail["text"].(string)
		if !ok || len(prefix) < 318 || len(prefix) > 320 || !strings.HasPrefix(text, prefix) ||
			a.DesktopDetails != (i >= 3) || a.BodyRef == nil || a.BodyRef.Bytes != len(text) ||
			a.BodyRef.Truncated != (i == 1) || a.BodyRef.Partial != (i == 2) {
			t.Fatalf("wrong projection for steer %d", i)
		}
	}
}
