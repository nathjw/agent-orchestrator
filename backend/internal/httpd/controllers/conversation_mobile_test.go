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

func (f *fakeConversationService) SnapshotPage(_ context.Context, _ domain.SessionID, before, after, limit int64) (chatsvc.Snapshot, error) {
	if f.page != nil {
		return f.page(before, after, limit), nil
	}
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

func TestMobileSteerProjection(t *testing.T) {
	// The encoded string fits the row budget by itself. The enclosing
	// activity pushes it over even with an ordinary summary.
	const template = "Orchestrator review feedback (v1):\n" +
		`{"pr":"https://github.com/example/atlas/pull/84","comments":[{"author":"lee","body":"%s"}],"reviews":[]}` +
		"\n\nAddress the entire feedback set, including any feedback received while working."
	empty, _ := json.Marshal(fmt.Sprintf(template, ""))
	text := fmt.Sprintf(template, strings.Repeat("x", 32760-len(empty)))
	for _, tc := range []struct {
		name, summary, extra, format string
	}{
		{"row overhead", "Guidance", "", "markdown"},
		{"malformed flag", "Guidance", `,"textTruncated":"true"`, "markdown"},
		{"large metadata", strings.Repeat("x", 33000), `,"senderSessionId":12`, "details"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			detail := fmt.Sprintf(`{"event":"steer","origin":"automation","text":%q%s,"providerInputText":"private replay","providerInputContent":[{"data":"private image"}]}`, text, tc.extra)
			srv := conversationTestServer(t, &fakeConversationService{snapshot: chatsvc.Snapshot{
				SessionID: "task", Mode: "chat", Activities: []domain.ConversationActivity{{
					ID: "guide", Sequence: 1, Kind: "system", Summary: tc.summary, Detail: []byte(detail),
				}},
			}})
			const route = "/api/v1/sessions/task/conversation"
			get := func(suffix string, out any) {
				t.Helper()
				raw, status, _ := doRequest(t, srv, "GET", route+suffix, "")
				if status != 200 || strings.Contains(string(raw), "providerInput") || strings.Contains(string(raw), "private") ||
					json.Unmarshal(raw, out) != nil {
					t.Fatalf("invalid or unsanitized response for %s (status %d)", suffix, status)
				}
			}
			var page controllers.ConversationSnapshotResponse
			get("?mobilePage=true&limit=12", &page)
			if len(page.Activities) != 1 {
				t.Fatal("missing steer")
			}
			a := page.Activities[0]
			ref := a.BodyRef
			if ref == nil || ref.Format != tc.format || a.DesktopDetails != (tc.extra != "") {
				t.Fatalf("unexpected projection: ref=%+v desktopDetails=%v", ref, a.DesktopDetails)
			}
			var joined strings.Builder
			for joined.Len() < ref.Bytes {
				var section controllers.ConversationSectionResponse
				get(fmt.Sprintf("/section?sequence=1&offset=%d&token=%s", joined.Len(), ref.Token), &section)
				if section.Token != ref.Token || section.Offset != joined.Len() || len(section.Text) == 0 {
					t.Fatal("invalid section")
				}
				joined.WriteString(section.Text)
				if section.Next != joined.Len() {
					t.Fatal("incorrect cursor")
				}
			}
			if tc.format == "markdown" {
				if a.Detail["text"] != text[:320] || joined.String() != text {
					t.Fatal("wrong prefix or body")
				}
			} else {
				var data struct{ Detail map[string]any }
				if json.Unmarshal([]byte(joined.String()), &data) != nil || data.Detail["text"] != text || len(data.Detail) != 3 {
					t.Fatal("details should contain only display fields")
				}
			}
		})
	}
}

// Each case exceeds the original 192 KiB budget even at limit=1,
// independently of the message body and desktop-only diagnostics.
func TestMobileOversizedStateAndRow(t *testing.T) {
	huge := strings.Repeat("🌊<&", 36000) + "last"
	for _, tc := range []string{"envelope", "row", "decision", "queue"} {
		t.Run(tc, func(t *testing.T) {
			snapshot := chatsvc.Snapshot{
				SessionID: "task", Mode: "chat", Controller: "busy",
				Conversation: domain.ConversationRecord{ID: "chat", ActiveBranchID: "branch", LatestSequence: 3,
					ThreadState: &domain.ConversationThreadState{Status: "active", WaitingOn: []string{"waiting_on_user_input"}}},
				Turns: []domain.ConversationTurn{{ID: "live", State: "running", ProviderTurnID: "provider"}},
				Messages: []domain.ConversationMessage{{ID: "old", Sequence: 1, Role: "user", Text: "Question"},
					{ID: "report", Sequence: 2, Revision: 7, Role: "assistant", Text: "Report", TurnID: "live"}},
				Activities: []domain.ConversationActivity{{ID: "question", Kind: "user_input", Status: "pending", RequestID: "request", Sequence: 3,
					Revision: 2, TurnID: "live", Detail: []byte(`{"message":"Which route?","interactionToken":"private"}`)}},
			}
			switch tc {
			case "envelope":
				snapshot.Conversation.Settings.Model = huge
			case "row":
				snapshot.Activities = nil
				snapshot.Conversation.LatestSequence = 2
				m := &snapshot.Messages[1]
				m.SenderProjectID = huge
				m.Text = huge
				m.Streaming = true
			case "decision":
				snapshot.Activities[0].RequestID = huge
				snapshot.Activities[0].Detail, _ = json.Marshal(map[string]string{"message": huge, "interactionToken": "private"})
			case "queue":
				for i := range 2500 {
					snapshot.Turns = append(snapshot.Turns, domain.ConversationTurn{ID: fmt.Sprint("queued-", i), State: "queued"})
				}
			}
			for _, route := range []string{"/api/v1/sessions/task/conversation", "/api/v1/reviews/panel/conversation"} {
				fake := &fakeConversationService{snapshot: snapshot, reviewSnapshot: snapshot}
				srv := conversationTestServer(t, fake)
				get := func(path string, out any) {
					t.Helper()
					raw, status, _ := doRequest(t, srv, "GET", route+path, "")
					if status != 200 || len(raw) > 192<<10 || strings.Contains(string(raw), "private") || json.Unmarshal(raw, out) != nil {
						t.Fatalf("%s: status=%d bytes=%d", route, status, len(raw))
					}
				}
				var page controllers.ConversationSnapshotResponse
				get("?mobilePage=true&limit=1", &page)
				if page.ConversationID != "chat" || page.ActiveBranchID != "branch" || page.Controller != "busy" || page.LiveStateIncomplete ||
					len(page.Turns) == 0 || page.Turns[0].ProviderTurnID != "provider" || len(page.ThreadState.WaitingOn) != 1 ||
					(route == "/api/v1/reviews/panel/conversation") != (page.ReviewID == "panel") {
					t.Fatal("lost live state")
				}
				ref, seq, query := page.MetadataRef, 0, "&pageLimit=1"
				if tc == "row" {
					m := page.Messages[len(page.Messages)-1]
					if m.ID != "report" || m.Sequence != 2 || m.Revision != 7 || m.BodyRef == nil || !m.BodyRef.Partial || !strings.HasPrefix(huge, m.Text) {
						t.Fatal("lost latest row or partial reply")
					}
					ref, seq, query = m.MetadataRef, 2, ""
				} else {
					if len(page.Activities) != 1 || page.Activities[0].Status != "pending" {
						t.Fatal("lost pending question")
					}
					a := page.Activities[0]
					if tc == "decision" {
						if len(a.Detail) > 0 || !a.DesktopDetails {
							t.Fatal("partial question actionable")
						}
						ref, seq, query = a.MetadataRef, 3, ""
					} else if a.RequestID != "request" || a.Detail["message"] != "Which route?" {
						t.Fatal("ordinary question changed")
					}
				}
				if ref == nil || ref.Format != "metadata" || ref.Bytes <= 192<<10 || (tc == "queue") != page.TurnsDeferred {
					t.Fatal("missing bounded continuation")
				}
				path := fmt.Sprintf("/section?sequence=%d&token=%s%s", seq, ref.Token, query)
				if seq == 0 {
					for suffix, want := range map[string]int{"&beforeSequence=4": 409, "&pageLimit=1": 400, "&extra=1": 400} {
						_, got, _ := doRequest(t, srv, "GET", route+path+"&offset=0"+suffix, "")
						if got != want {
							t.Fatalf("metadata cursor %s: %d", suffix, got)
						}
					}
				}
				var all strings.Builder
				for all.Len() < ref.Bytes {
					var part controllers.ConversationSectionResponse
					get(fmt.Sprintf("%s&offset=%d", path, all.Len()), &part)
					if part.Offset != all.Len() || part.Token != ref.Token || len(part.Text) == 0 || len(part.Text) > 16<<10 || !utf8.ValidString(part.Text) {
						t.Fatal("invalid section")
					}
					all.WriteString(part.Text)
					if part.Next != all.Len() {
						t.Fatal("wrong cursor")
					}
				}
				want := huge
				if tc == "queue" {
					want = "queued-2499"
				}
				if all.Len() != ref.Bytes || !json.Valid([]byte(all.String())) || !strings.Contains(all.String(), want) || strings.Contains(all.String(), "private") {
					t.Fatal("lossy metadata")
				}
				fake.snapshot.Conversation.ActiveBranchID = "changed"
				fake.reviewSnapshot.Conversation.ActiveBranchID = "changed"
				_, status, _ := doRequest(t, srv, "GET", route+path+"&offset=0", "")
				if status != 409 {
					t.Fatal("accepted changed branch")
				}
			}
		})
	}
}

func TestMobileConversationStructuredHistory(t *testing.T) {
	quote := strings.Repeat("🧭", 55000) + "end of quote"
	content, _ := json.Marshal([]map[string]string{{"type": "excerpt", "text": quote}, {"type": "file", "name": "first.txt"}, {"type": "file", "name": "last.txt"}})
	s := chatsvc.Snapshot{SessionID: "task", Mode: "chat", Controller: "ready",
		Conversation: domain.ConversationRecord{ID: "chat", ActiveBranchID: "branch", LatestSequence: 14},
		Messages:     []domain.ConversationMessage{{ID: "prompt", Role: "user", Origin: "human", Sequence: 1, Revision: 3, ClientMessageID: "sent", Text: "Compare", DeliveryContentJSON: string(content)}},
		Activities:   []domain.ConversationActivity{{ID: "step", Kind: "command", Sequence: 2, ProviderItemID: quote, Status: "completed", CommandOutput: "final output"}}}
	for i := 3; i <= 14; i++ {
		s.Messages = append(s.Messages, domain.ConversationMessage{ID: fmt.Sprint(i), Sequence: int64(i), Role: "assistant", Text: strings.Repeat("x", 31000)})
	}
	fake := &fakeConversationService{snapshot: s}
	srv := conversationTestServer(t, fake)
	const base = "/api/v1/sessions/task/conversation"
	before := int64(15)
	var ref *controllers.ConversationBodyRef
	for before > 1 {
		raw, status, _ := doRequest(t, srv, "GET", fmt.Sprintf("%s?mobilePage=true&beforeSequence=%d&limit=12", base, before), "")
		var p controllers.ConversationSnapshotResponse
		if status != 200 || len(raw) > 192<<10 || json.Unmarshal(raw, &p) != nil || p.OldestSequence <= 0 || p.OldestSequence >= before ||
			int64(len(p.Messages)+len(p.Activities)) != before-p.OldestSequence || p.HasMoreBefore != (p.OldestSequence > 1) {
			t.Fatal("gap or stalled cursor")
		}
		for _, a := range p.Activities {
			if a.Sequence != 2 || a.MetadataRef == nil || a.BodyRef == nil {
				t.Fatal("missing oversized step")
			}
		}
		if p.OldestSequence == 1 {
			m := p.Messages[0]
			if m.ID != "prompt" || m.Revision != 3 || m.ClientMessageID != "sent" || len(m.Content) != 3 || m.Content[0].Type != "excerpt" ||
				m.Content[1].Name != "first.txt" || m.Content[2].Name != "last.txt" || m.MetadataRef == nil {
				t.Fatal("lost prompt context")
			}
			ref = m.MetadataRef
		}
		before = p.OldestSequence
	}
	path := fmt.Sprintf("%s/section?sequence=1&token=%s&offset=%d", base, ref.Token, ref.Bytes-1)
	raw, status, _ := doRequest(t, srv, "GET", path, "")
	var last controllers.ConversationSectionResponse
	if status != 200 || json.Unmarshal(raw, &last) != nil || last.Text != "}" || last.Next != ref.Bytes {
		t.Fatal("last byte unreachable")
	}
	fake.snapshot.Messages[0].Revision++
	if _, status, _ := doRequest(t, srv, "GET", path, ""); status != 409 {
		t.Fatal("accepted stale metadata")
	}
}

func TestMobileDeferredQueueMembership(t *testing.T) {
	s := chatsvc.Snapshot{SessionID: "task", Mode: "chat", Controller: "busy", Conversation: domain.ConversationRecord{ID: "chat", LatestSequence: 1000}}
	for i := int64(1); i <= 1000; i++ {
		id := fmt.Sprint(i)
		s.Turns = append(s.Turns, domain.ConversationTurn{ID: id, State: "queued", QueuedPrompt: &domain.QueuedPromptReference{MessageID: id, Sequence: i, Revision: 1}})
	}
	s.Messages = []domain.ConversationMessage{{ID: "1000", TurnID: "1000", Sequence: 1000, Revision: 1, Role: "user", Origin: "human", Text: "From phone", ClientMessageID: "local"}}
	srv := conversationTestServer(t, &fakeConversationService{snapshot: s})
	raw, status, _ := doRequest(t, srv, "GET", "/api/v1/sessions/task/conversation?mobilePage=true&limit=1", "")
	var page controllers.ConversationSnapshotResponse
	if status != 200 || len(raw) > 192<<10 || json.Unmarshal(raw, &page) != nil || !page.TurnsDeferred || len(page.Messages) != 1 || len(page.Turns) == 0 || page.Turns[len(page.Turns)-1].ID == "1000" {
		t.Fatal("expected newest message outside the retained queue prefix")
	}
	if !page.Messages[0].Queued {
		t.Fatal("newest prompt lost queue membership")
	}
}

func TestMobileProjectedTurnArtifacts(t *testing.T) {
	s := chatsvc.Snapshot{SessionID: "task", Mode: "chat", Controller: "ready", Conversation: domain.ConversationRecord{ID: "chat", LatestSequence: 1, ProviderTitle: strings.Repeat("t", 200<<10)},
		Turns:    []domain.ConversationTurn{{ID: "done", State: "completed", Artifacts: &domain.ConversationTurnArtifacts{Files: []domain.ConversationTurnArtifact{{Path: "report.html", Status: "added"}}}}},
		Messages: []domain.ConversationMessage{{ID: "m", TurnID: "done", Sequence: 1, Role: "assistant", Text: "Results"}}}
	srv := conversationTestServer(t, &fakeConversationService{snapshot: s})
	raw, status, _ := doRequest(t, srv, "GET", "/api/v1/sessions/task/conversation?mobilePage=true&limit=1", "")
	var page controllers.ConversationSnapshotResponse
	if status != 200 || len(raw) > 192<<10 || json.Unmarshal(raw, &page) != nil || page.MetadataRef == nil || len(page.Turns) != 1 || page.Turns[0].Artifacts == nil || len(page.Turns[0].Artifacts.Files) != 1 || page.Turns[0].Artifacts.Files[0].Path != "report.html" {
		t.Fatal("large title removed a small report link")
	}
}

func TestMobileReportCapMetadata(t *testing.T) {
	// Model SQLite's shared 64-report projection. In isolation the second
	// message has 40 reports. The original history page attaches only 24.
	fake := &fakeConversationService{page: func(before, after, limit int64) chatsvc.Snapshot {
		s := chatsvc.Snapshot{SessionID: "task", Mode: "chat", Controller: "ready", Conversation: domain.ConversationRecord{ID: "chat", LatestSequence: 3}}
		left := 64
		for seq := max(1, before-limit); seq < before; seq++ {
			p := &domain.MessagePresentation{Metadata: &domain.MessageMetadata{}}
			for n := 0; n < 40; n++ {
				if left == 0 {
					p.ReportsTruncated = true
					break
				}
				p.Reports = append(p.Reports, domain.MessagePresentationReport{ID: fmt.Sprintf("%d-%d", seq, n), Text: strings.Repeat("x", 2048)})
				left--
			}
			s.Messages = append(s.Messages, domain.ConversationMessage{ID: fmt.Sprint(seq), Sequence: seq, Role: "user", Origin: "automation", Text: "Reports", Presentation: p})
		}
		return s
	}}
	srv := conversationTestServer(t, fake)
	const path = "/api/v1/sessions/task/conversation"
	raw, status, _ := doRequest(t, srv, "GET", path+"?mobilePage=true&beforeSequence=3&limit=2", "")
	var page controllers.ConversationSnapshotResponse
	if status != 200 || json.Unmarshal(raw, &page) != nil || len(page.Messages) != 2 || page.Messages[1].MetadataRef == nil {
		t.Fatal("missing report metadata")
	}
	ref := page.Messages[1].MetadataRef
	if ref.PageLimit != 2 || ref.BeforeSequence != 3 {
		t.Fatal("missing original report range")
	}
	query := "/section?sequence=2&token=" + ref.Token
	if _, status, _ := doRequest(t, srv, "GET", path+query+"&offset=0", ""); status != 409 {
		t.Fatal("accepted a mismatched single-row projection")
	}
	query += fmt.Sprintf("&pageLimit=%d&beforeSequence=%d", ref.PageLimit, ref.BeforeSequence)
	var all strings.Builder
	for all.Len() < ref.Bytes {
		raw, status, _ = doRequest(t, srv, "GET", path+query+fmt.Sprintf("&offset=%d", all.Len()), "")
		var part controllers.ConversationSectionResponse
		if status != 200 || json.Unmarshal(raw, &part) != nil || part.Text == "" {
			t.Fatalf("unchanged report metadata returned %d", status)
		}
		all.WriteString(part.Text)
	}
	var m controllers.ConversationMessageResponse
	if json.Unmarshal([]byte(all.String()), &m) != nil || m.Presentation == nil || len(m.Presentation.Reports) != 24 || !m.Presentation.ReportsTruncated {
		t.Fatal("wrong report projection")
	}
}

func TestMobileEarlierTurnMetadata(t *testing.T) {
	fake := &fakeConversationService{page: func(before, after, limit int64) chatsvc.Snapshot {
		s := chatsvc.Snapshot{SessionID: "task", Mode: "chat", Controller: "ready", Conversation: domain.ConversationRecord{ID: "chat", LatestSequence: 2}}
		if before == 2 {
			s.Turns = []domain.ConversationTurn{{ID: "done", State: "completed", Plan: &domain.ConversationPlan{Explanation: "Original plan" + strings.Repeat("x", 200<<10)}}}
			s.Messages = []domain.ConversationMessage{{ID: "old", Sequence: 1, Role: "assistant", TurnID: "done", Text: "Results"}}
		} else {
			s.Messages = []domain.ConversationMessage{{ID: "new", Sequence: 2, Role: "assistant", Text: "Latest"}}
		}
		return s
	}}
	srv := conversationTestServer(t, fake)
	const path = "/api/v1/sessions/task/conversation"
	read := func(query string) controllers.ConversationSnapshotResponse {
		t.Helper()
		raw, status, _ := doRequest(t, srv, "GET", path+"?mobilePage=true&limit=1"+query, "")
		var page controllers.ConversationSnapshotResponse
		if status != 200 || json.Unmarshal(raw, &page) != nil || len(raw) > 192<<10 {
			t.Fatal("invalid page")
		}
		return page
	}
	head := read("")
	older := read("&beforeSequence=2")
	ref := older.MetadataRef
	if head.MetadataRef != nil || ref == nil || ref.PageLimit != 1 || ref.BeforeSequence != 2 {
		t.Fatal("missing earlier range")
	}
	raw, status, _ := doRequest(t, srv, "GET", path+"/section?sequence=0&offset=0&beforeSequence=2&pageLimit=1&token="+ref.Token, "")
	if status != 200 || !strings.Contains(string(raw), "Original plan") {
		t.Fatal("earlier plan inaccessible")
	}
}

// The queue alone fits the ordinary state budget, but not the smaller
// projected turn budget on the head carrying the oversized completed plan.
func TestMobileDeferredQueueAcrossPages(t *testing.T) {
	var turns []domain.ConversationTurn
	for i := 1; i <= 400; i++ {
		id := fmt.Sprintf("prompt-%04d", i)
		turns = append(turns, domain.ConversationTurn{ID: id, State: "queued",
			QueuedPrompt: &domain.QueuedPromptReference{MessageID: id, Sequence: int64(i), Revision: 1}})
	}
	fake := &fakeConversationService{page: func(before, after, limit int64) chatsvc.Snapshot {
		s := chatsvc.Snapshot{SessionID: "task", Mode: "chat", Controller: "busy", Conversation: domain.ConversationRecord{ID: "chat", LatestSequence: 401}, Turns: turns}
		if before == 0 {
			s.Turns = append(s.Turns, domain.ConversationTurn{ID: "done", State: "completed", Plan: &domain.ConversationPlan{Explanation: strings.Repeat("x", 100<<10)}})
			s.Messages = []domain.ConversationMessage{{ID: "head", TurnID: "done", Sequence: 401, Role: "assistant"}}
		} else {
			s.Messages = []domain.ConversationMessage{{ID: "prompt-0400", TurnID: "prompt-0400", Sequence: 400, Role: "user", Origin: "human", Revision: 1}}
		}
		return s
	}}
	srv := conversationTestServer(t, fake)
	read := func(cursor string) controllers.ConversationSnapshotResponse {
		t.Helper()
		raw, status, _ := doRequest(t, srv, "GET", "/api/v1/sessions/task/conversation?mobilePage=true&limit=12"+cursor, "")
		var p controllers.ConversationSnapshotResponse
		if status != 200 || len(raw) > 192<<10 || json.Unmarshal(raw, &p) != nil || len(p.Messages) != 1 {
			t.Fatal("invalid page")
		}
		return p
	}
	head, older := read(""), read("&beforeSequence=401")
	if !head.TurnsDeferred || older.TurnsDeferred || len(older.Turns) != len(turns) || len(head.Turns) >= len(turns) {
		t.Fatalf("expected mixed projections, got %d and %d turns", len(head.Turns), len(older.Turns))
	}
	if !older.Messages[0].Queued {
		t.Fatal("complete earlier page lost prompt membership")
	}
	if len(head.QueueRevision) != 64 || head.QueueRevision != older.QueueRevision || read("").QueueRevision != head.QueueRevision {
		t.Fatal("unstable queue revision")
	}
	turns[399].QueuedPrompt.Revision++
	edited := read("")
	if edited.QueueRevision == head.QueueRevision || read("&beforeSequence=401").Messages[0].Queued {
		t.Fatal("missed edit outside prefix")
	}
	turns = turns[:399]
	if read("").QueueRevision == edited.QueueRevision {
		t.Fatal("missed cancellation outside prefix")
	}
}
