package controllers

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
)

// Leave headroom for Moshi's number and string re-encoding as well as the
// WebView envelope. Count the actual JSON, including escaping, on both routes.
const mobilePageBytes = 192 << 10
const mobileRowBytes = 32 << 10
const sectionBytes = 16 << 10

type ConversationBodyRef struct {
	Token     string `json:"token"`
	Format    string `json:"format" enum:"markdown,output,details"`
	Bytes     int    `json:"bytes"`
	Truncated bool   `json:"truncated"`
	Partial   bool   `json:"partial"`
}

type ConversationSectionResponse struct {
	Token  string `json:"token"`
	Offset int    `json:"offset"`
	Text   string `json:"text"`
	Next   int    `json:"next"`
}

func wireSize(value any) int {
	b, err := json.Marshal(value)
	if err != nil {
		return mobilePageBytes + 1
	}
	return len(b)
}

func prefix(text string, n int) string {
	if len(text) <= n {
		return text
	}
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n]
}

// Include the content as some streaming updates don't advance revision.
// A token never grants access. Every section goes through the owner's current
// snapshot and active branch, including the normal detail sanitization.
func (p *ConversationSnapshotResponse) bodyRef(id string, sequence, revision int64, format, text string) *ConversationBodyRef {
	hash := sha256.New()
	_ = json.NewEncoder(hash).Encode([]any{p.SessionID, p.ReviewID, p.ConversationID, p.ActiveBranchID, id, sequence, revision, format})
	_, _ = io.WriteString(hash, text)
	return &ConversationBodyRef{Token: fmt.Sprintf("%x", hash.Sum(nil)), Bytes: len(text), Format: format}
}

// Keep every non-excerpt slot for image positions and the total count.
// If the labels alone exceed the remaining attachment budget, defer the
// whole set to Desktop so a partial list cannot renumber surviving images.
func compactPromptContent(content []ConversationContentSummaryResponse, files []PromptFileResponse) ([]ConversationContentSummaryResponse, []PromptFileResponse) {
	if len(files) == 0 {
		return nil, nil
	}
	left := mobileRowBytes - wireSize(files) - 2
	var slots []ConversationContentSummaryResponse
	for _, part := range content {
		if part.Type == "excerpt" {
			continue
		}
		slot := ConversationContentSummaryResponse{Type: part.Type, Name: part.Name}
		size := wireSize(slot)
		if slot.Name == "" || size > 512 {
			slot = ConversationContentSummaryResponse{Type: "file", Name: "Attachment"}
			size = wireSize(slot)
		}
		left -= size + 1
		if left < 0 {
			return nil, nil
		}
		slots = append(slots, slot)
	}
	return slots, files
}

func (p *ConversationSnapshotResponse) projectMessage(m *ConversationMessageResponse) string {
	text := m.Text
	if len(text) > mobileRowBytes || wireSize(text) > mobileRowBytes {
		m.BodyRef = p.bodyRef(m.ID, m.Sequence, m.Revision, "markdown", text)
		m.Text = prefix(text, 320)
		m.EditAvailable = false
	}
	if len(m.SenderDisplayName) > 512 {
		m.DesktopDetails = true
		m.SenderDisplayName = prefix(m.SenderDisplayName, 512) + "…"
	}
	if wireSize(m) > mobileRowBytes+4096 {
		m.DesktopDetails = true
		m.Presentation, m.MessageMetadata = nil, nil
		m.Content, m.PromptFiles = compactPromptContent(m.Content, m.PromptFiles)
		m.EditAvailable = false
	}
	return text
}

func (p *ConversationSnapshotResponse) projectActivity(a *ConversationActivityResponse) string {
	decision := a.ActivityKind == "approval" || a.ActivityKind == "user_input"
	if decision {
		if wireSize(a) > mobileRowBytes {
			// Never supply half a decision to a renderer that can approve it.
			a.DesktopDetails = true
			a.Summary = "Review this request on Desktop"
			a.Detail, a.Content, a.Presentation = nil, nil, nil
		}
		return ""
	}
	full := a.Detail
	output, _ := full["output"].(string)
	text, _ := full["text"].(string)
	format, body := "", ""
	if len(output) > 1024 {
		format, body = "output", output
		a.Detail = maps.Clone(full)
		capActivityOutput(a.Detail, 1024)
		if text == output {
			a.Detail["text"] = a.Detail["output"]
		}
	} else if len(text) > mobileRowBytes || wireSize(text) > mobileRowBytes ||
		(a.ActivityKind == "system" && full["event"] == "steer" && len(text) > 320 && wireSize(a) > mobileRowBytes) {
		// A steer can fit alone but overflow once wrapped in its activity.
		// Try a text prefix before falling back to the full details object.
		format, body = "markdown", text
		a.Detail = maps.Clone(full)
		a.Detail["text"] = prefix(text, 320)
	}
	if wireSize(a) > mobileRowBytes {
		// Keep typed receipts, command and status where possible. Never expose
		// an abbreviated structured object as a complete action.
		data, _ := json.Marshal(struct {
			Summary string         `json:"summary"`
			Detail  map[string]any `json:"detail"`
		}{a.Summary, full})
		format, body = "details", string(data)
		a.Summary = prefix(a.Summary, 320)
		a.Detail = map[string]any{}
		for _, key := range []string{"event", "origin", "clientMessageId", "sourceTurnId", "senderSessionId", "senderProjectId", "senderDisplayName", "command", "exitCode", "success"} {
			if v, ok := full[key]; ok && wireSize(v) <= 2048 {
				a.Detail[key] = v
			}
		}
		if wireSize(a) > mobileRowBytes {
			a.Content, a.PromptFiles = compactPromptContent(a.Content, a.PromptFiles)
			a.Presentation = nil
			a.DesktopDetails = true
		}
	}
	if body != "" {
		a.BodyRef = p.bodyRef(a.ID, a.Sequence, a.Revision, format, body)
		a.BodyRef.Truncated = full["outputTruncated"] == true || full["textTruncated"] == true
		a.BodyRef.Partial = full["outputMayBePartial"] == true
	}
	return body
}

func writeMobilePage(w http.ResponseWriter, r *http.Request, p ConversationSnapshotResponse) {
	p.MobilePage = true
	// Omit desktop-only diagnostics if the repeated envelope is large.
	messages, activities := p.Messages, p.Activities
	p.Messages, p.Activities = []ConversationMessageResponse{}, []ConversationActivityResponse{}
	if wireSize(p) > mobilePageBytes/3 {
		// Numerous smaller diffs can also exceed the budget together.
		for i := range p.Turns {
			t := &p.Turns[i]
			t.Diff, t.Plan, t.UsageLimit = nil, nil, nil
			if len(t.ErrorMessage) > 512 {
				t.ErrorMessage = prefix(t.ErrorMessage, 512) + "…"
			}
		}
		p.DesktopDetails = true
		p.Goal, p.MCPServers, p.Account, p.ModelReroute = nil, nil, nil, nil
		p.RateLimits, p.BranchPoints, p.BranchMaterialization = nil, nil, nil
		p.Title = ""
		if wireSize(p) > mobilePageBytes/2 {
			if p.ThreadState != nil {
				p.ThreadState.WaitingOn = nil
			}
			if p.Usage != nil && len(p.Usage.Currency) > 64 {
				p.Usage.Currency = ""
			}
			for i := range p.Turns {
				p.Turns[i].Artifacts = nil
			}
		}
	}
	// Walk both ordered arrays backwards. Stop at the first row that
	// doesn't fit, even if a smaller older row would fit in its place.
	left := mobilePageBytes - wireSize(p) - 128
	i, j := len(messages), len(activities)
	for i+j > 0 {
		message := j == 0 || i > 0 && messages[i-1].Sequence > activities[j-1].Sequence
		var n int
		if message {
			m := &messages[i-1]
			p.projectMessage(m)
			n = wireSize(m)
		} else {
			a := &activities[j-1]
			p.projectActivity(a)
			n = wireSize(a)
		}
		if n+1 > left {
			break
		}
		left -= n + 1
		if message {
			i--
			p.OldestSequence = messages[i].Sequence
		} else {
			j--
			p.OldestSequence = activities[j].Sequence
		}
	}
	p.Messages, p.Activities = messages[i:], activities[j:]
	p.HasMoreBefore = p.HasMoreBefore || i+j > 0
	if (i+j > 0 && len(p.Messages)+len(p.Activities) == 0) || wireSize(p) > mobilePageBytes {
		envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "CHAT_PAGE_METADATA_LIMIT", "Open this conversation on Desktop to inspect its live state.", nil)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, p)
}

func (c *ConversationsController) section(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	seq, err := strconv.ParseInt(q.Get("sequence"), 10, 54)
	offset, parseErr := strconv.Atoi(q.Get("offset"))
	if err != nil || seq < 1 || parseErr != nil || offset < 0 || len(q.Get("token")) != 64 ||
		len(q) != 3 || len(q["sequence"]) != 1 || len(q["offset"]) != 1 || len(q["token"]) != 1 {
		envelope.WriteAPIError(w, r, 400, "validation", "CHAT_SECTION_INVALID", "Invalid section cursor.", nil)
		return
	}
	var snapshot chatsvc.Snapshot
	review := chi.URLParam(r, "reviewId")
	if review != "" {
		svc, ok := c.reviewService(w, r)
		if !ok {
			return
		}
		snapshot, err = svc.SnapshotPageForReview(r.Context(), review, seq+1, 1)
	} else if svc, ok := c.Svc.(pagedConversationService); ok {
		snapshot, err = svc.SnapshotPage(r.Context(), domain.SessionID(chi.URLParam(r, "sessionId")), seq+1, 0, 1)
	} else {
		envelope.WriteAPIError(w, r, 501, "unsupported", "CHAT_SECTION_UNSUPPORTED", "Section reads unavailable.", nil)
		return
	}
	if err != nil {
		writeConversationErrorWithCode(w, r, err, "CONVERSATION_READ_FAILED", "Conversation read failed")
		return
	}
	page := conversationPageResponse(snapshot, true)
	page.ReviewID = review
	// The cursor already pins the exact body. Keep the legacy section
	// query valid in both upgrade directions, including older hosts that
	// reject any additional parameters.
	body := func() (*ConversationBodyRef, string) {
		for _, m := range page.Messages {
			if m.Sequence == seq {
				text := page.projectMessage(&m)
				return m.BodyRef, text
			}
		}
		for _, a := range page.Activities {
			if a.Sequence == seq {
				text := page.projectActivity(&a)
				return a.BodyRef, text
			}
		}
		return nil, ""
	}
	ref, text := body()
	if review == "" && (ref == nil || ref.Token != q.Get("token")) {
		c.promptFiles(r.Context(), snapshot, &page, "")
		ref, text = body()
	}
	if ref == nil || ref.Token != q.Get("token") || offset >= len(text) || !utf8.RuneStart(text[offset]) {
		envelope.WriteAPIError(w, r, 409, "conflict", "CHAT_SECTION_CHANGED", "Refresh the conversation and open this entry again.", nil)
		return
	}
	part := prefix(text[offset:], sectionBytes)
	if len(part) < len(text)-offset {
		if split := strings.LastIndex(part, "\n\n"); split > sectionBytes/2 {
			part = part[:split+2]
		}
	}
	envelope.WriteJSON(w, 200, ConversationSectionResponse{ref.Token, offset, part, offset + len(part)})
}
