package controllers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	jsonv2 "encoding/json/v2"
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
	// Snapshot metadata and page-budgeted report presentations pin the original range.
	PageLimit      int64  `json:"pageLimit,omitempty"`
	BeforeSequence int64  `json:"beforeSequence,omitempty"`
	AfterSequence  int64  `json:"afterSequence,omitempty"`
	Token          string `json:"token"`
	Format         string `json:"format" enum:"markdown,output,details,metadata"`
	Bytes          int    `json:"bytes"`
	Truncated      bool   `json:"truncated"`
	Partial        bool   `json:"partial"`
}

type ConversationSectionResponse struct {
	Token  string `json:"token"`
	Offset int    `json:"offset"`
	Text   string `json:"text"`
	Next   int    `json:"next"`
}

type byteCount int

func (n *byteCount) Write(b []byte) (int, error) {
	*n += byteCount(len(b))
	if *n > mobilePageBytes {
		return 0, io.ErrShortWrite
	}
	return len(b), nil
}

func wireSize(value any) int {
	var n byteCount
	if jsonv2.MarshalWrite(&n, value, json.DefaultOptionsV1()) != nil {
		return mobilePageBytes + 1
	}
	return int(n)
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
	size := len(text)
	for len(text) > 0 {
		n := min(sectionBytes, len(text))
		_, _ = io.WriteString(hash, text[:n])
		text = text[n:]
	}
	return &ConversationBodyRef{Token: fmt.Sprintf("%x", hash.Sum(nil)), Bytes: size, Format: format}
}

// Keep every non-excerpt slot for image positions and the total count.
// If the labels alone exceed the remaining attachment budget, defer the
// whole set to the metadata reader instead of renumbering surviving images.
func compactPromptContent(content []ConversationContentSummaryResponse, files []PromptFileResponse) ([]ConversationContentSummaryResponse, []PromptFileResponse) {
	left := mobileRowBytes - wireSize(files) - 2
	if left < 0 {
		return nil, nil
	}
	var slots []ConversationContentSummaryResponse
	for _, part := range content {
		slot := ConversationContentSummaryResponse{Type: part.Type, Name: part.Name}
		if part.Type == "excerpt" {
			slot = ConversationContentSummaryResponse{Type: "excerpt", Text: prefix(part.Text, 512), Comment: prefix(part.Comment, 256),
				SourceConversationID: part.SourceConversationID, SourceMessageID: part.SourceMessageID, SourceRevision: part.SourceRevision}
			if len(slot.Text) < len(part.Text) {
				slot.Text += "…"
			}
			if len(slot.Comment) < len(part.Comment) {
				slot.Comment += "…"
			}
		}
		size := wireSize(slot)
		if part.Type != "excerpt" && (slot.Name == "" || size > 512) {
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

func (p *ConversationSnapshotResponse) projectMessage(ctx context.Context, m *ConversationMessageResponse, cursor mobileRange, offset int) (string, string) {
	original := *m
	text := m.Text
	if len(text) > mobileRowBytes || wireSize(text) > mobileRowBytes {
		m.BodyRef = p.bodyRef(m.ID, m.Sequence, m.Revision, "markdown", text)
		m.BodyRef.Partial = m.Streaming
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
	if !m.DesktopDetails {
		return text, ""
	}
	if wireSize(m) > mobileRowBytes+4096 && m.BodyRef == nil && len(text) > 320 {
		m.BodyRef = p.bodyRef(m.ID, m.Sequence, m.Revision, "markdown", text)
		m.BodyRef.Partial = m.Streaming
		m.Text = prefix(text, 320)
	}
	// The body has its own reader. Keep the quote, ordered attachment
	// descriptors, producer metadata and original identifiers together.
	if m.BodyRef != nil {
		original.Text = ""
	}
	original.BodyRef = m.BodyRef
	var part string
	// Presentations share a page-wide report cap. A single-row replay
	// could attach different reports even at the same message revision.
	if original.Presentation == nil {
		cursor = mobileRange{}
	}
	m.MetadataRef, part = p.metadata(ctx, original, cursor, offset)
	m.ID = boundedIdentity(m.ID)
	m.TurnID = boundedIdentity(m.TurnID)
	if wireSize(m.ClientMessageID) > 2048 {
		m.ClientMessageID = ""
	}
	if wireSize(m.SenderSessionID) > 2048 {
		m.SenderSessionID = ""
	}
	if wireSize(m.SenderProjectID) > 2048 {
		m.SenderProjectID = ""
	}
	return text, part
}

func (p *ConversationSnapshotResponse) projectActivity(ctx context.Context, a *ConversationActivityResponse, cursor mobileRange, offset int) (string, string) {
	original := *a
	metadata := func() string {
		var part string
		if original.Presentation == nil {
			cursor = mobileRange{}
		}
		a.MetadataRef, part = p.metadata(ctx, original, cursor, offset)
		a.ID = boundedIdentity(a.ID)
		a.TurnID = boundedIdentity(a.TurnID)
		if wireSize(a.ProviderItemID) > 2048 {
			a.ProviderItemID = ""
		}
		if wireSize(a.RequestID) > 2048 {
			a.RequestID = ""
		}
		return part
	}
	decision := a.ActivityKind == "approval" || a.ActivityKind == "user_input"
	if decision {
		if wireSize(a) > mobileRowBytes {
			// Never supply half a decision to a renderer that can approve it.
			a.DesktopDetails = true
			a.Summary = prefix(a.Summary, 320)
			a.Detail, a.Content, a.Presentation = nil, nil, nil
			return "", metadata()
		}
		return "", ""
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
		pin := []any{p.SessionID, p.ReviewID, p.ConversationID, p.ActiveBranchID, a.ID, a.Sequence, a.Revision, "details"}
		a.BodyRef, body = structuredSection(ctx, pin, struct {
			Summary string         `json:"summary"`
			Detail  map[string]any `json:"detail"`
		}{a.Summary, full}, offset, "details")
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
	if body != "" && a.BodyRef == nil {
		a.BodyRef = p.bodyRef(a.ID, a.Sequence, a.Revision, format, body)
	}
	if a.BodyRef != nil {
		a.BodyRef.Truncated = full["outputTruncated"] == true || full["textTruncated"] == true
		a.BodyRef.Partial = full["outputMayBePartial"] == true
	}
	if a.DesktopDetails && (original.Presentation != nil || len(original.Content) > 0 || len(original.PromptFiles) > 0 || wireSize(a) > mobileRowBytes) {
		return body, metadata()
	}
	return body, ""
}

// Index only prompts on this page. Hash all queued identities and revisions
// in delivery order from the original turns. This lets the phone reuse
// verified membership even when adjacent pages have different turn budgets.
func queuedRows(messages []ConversationMessageResponse, turns []ConversationTurnResponse) (map[int64]bool, string) {
	prompts := make(map[string]*ConversationMessageResponse)
	for i := range messages {
		m := &messages[i]
		if m.Role == "user" && m.TurnID != "" {
			prompts[m.TurnID] = m
		}
	}
	queued := make(map[int64]bool)
	var digest *json.Encoder
	h := sha256.New()
	for _, t := range turns {
		if t.State != "queued" || t.RolledBack {
			continue
		}
		if digest == nil {
			digest = json.NewEncoder(h)
		}
		_ = digest.Encode([]any{t.ID, t.QueuedPrompt})
		m := prompts[t.ID]
		ref := t.QueuedPrompt
		if m != nil && (ref == nil || ref.MessageID == m.ID && ref.Revision == m.Revision && ref.Sequence == m.Sequence) {
			queued[m.Sequence] = true
		}
	}
	if digest == nil {
		return queued, ""
	}
	return queued, fmt.Sprintf("%x", h.Sum(nil))
}

func writeMobilePage(w http.ResponseWriter, r *http.Request, p ConversationSnapshotResponse, cursor mobileRange) {
	p.MobilePage = true
	owner := p
	messages, activities := p.Messages, p.Activities
	p.Messages, p.Activities = []ConversationMessageResponse{}, []ConversationActivityResponse{}
	size := wireSize(p)
	if size > mobilePageBytes/3 {
		p.projectState(r, cursor)
		size = wireSize(p)
	}
	// The revision is a mobile cache hint, separate from the referenced
	// state. Account for it after sizing that state on either projection.
	queued, revision := queuedRows(messages, owner.Turns)
	p.QueueRevision = revision
	// Walk both ordered arrays backwards. Stop at the first row that
	// doesn't fit, even if a smaller older row would fit in its place.
	left := mobilePageBytes - size - 128
	if revision != "" {
		left -= len(`,"queueRevision":""`) + len(revision)
	}
	i, j := len(messages), len(activities)
	for i+j > 0 {
		if r.Context().Err() != nil {
			return
		}
		message := j == 0 || i > 0 && messages[i-1].Sequence > activities[j-1].Sequence
		var n int
		if message {
			m := &messages[i-1]
			owner.projectMessage(r.Context(), m, cursor, -1)
			m.Queued = queued[m.Sequence]
			n = wireSize(m)
		} else {
			a := &activities[j-1]
			owner.projectActivity(r.Context(), a, cursor, -1)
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
	if r.Context().Err() != nil {
		return
	}
	// Never advertise a non-advancing cursor for an invalid DTO.
	if size > mobilePageBytes/2 || i+j > 0 && len(p.Messages)+len(p.Activities) == 0 {
		envelope.WriteAPIError(w, r, 500, "internal", "CONVERSATION_READ_FAILED", "Invalid conversation snapshot.", nil)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, p)
}

func (c *ConversationsController) section(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	seq, err := strconv.ParseInt(q.Get("sequence"), 10, 54)
	offset, parseErr := strconv.Atoi(q.Get("offset"))
	review := chi.URLParam(r, "reviewId")
	before, after, limit := seq+1, int64(0), int64(1)
	valid := seq > 0 && len(q) == 3
	var cursor mobileRange
	if seq == 0 || q.Has("pageLimit") {
		var e1, e2, e3 error
		before, e1 = optionalPositiveInt64(q.Get("beforeSequence"))
		after, e2 = optionalPositiveInt64(q.Get("afterSequence"))
		limit, e3 = optionalPositiveInt64(q.Get("pageLimit"))
		valid = seq >= 0 && e1 == nil && e2 == nil && e3 == nil && limit >= 1 && limit <= 500 && (review == "" || after == 0)
		extra := 0
		if before != 0 {
			extra++
		}
		if after != 0 {
			extra++
		}
		valid = valid && len(q) == 4+extra && (seq == 0 || (before == 0 || seq < before) && seq > after)
		cursor = mobileRange{before, after, limit}
	}
	for _, values := range q {
		if len(values) != 1 {
			valid = false
		}
	}
	if !valid || err != nil || parseErr != nil || offset < 0 || len(q.Get("token")) != 64 {
		envelope.WriteAPIError(w, r, 400, "validation", "CHAT_SECTION_INVALID", "Invalid section cursor.", nil)
		return
	}
	var snapshot chatsvc.Snapshot
	if review != "" {
		svc, ok := c.reviewService(w, r)
		if !ok {
			return
		}
		snapshot, err = svc.SnapshotPageForReview(r.Context(), review, before, limit)
	} else if svc, ok := c.Svc.(pagedConversationService); ok {
		snapshot, err = svc.SnapshotPage(r.Context(), domain.SessionID(chi.URLParam(r, "sessionId")), before, after, limit)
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
	page.MobilePage = true
	token := q.Get("token")
	// Rebuild from this authorized snapshot. A metadata reader must never
	// splice in the current body, another branch or a different review.
	body := func() (*ConversationBodyRef, string) {
		if seq == 0 {
			page.ReviewBranchGuard = review != "" && c.ReviewPasses != nil
			page.CompactionBranchGuard = review == ""
			page.Messages, page.Activities = []ConversationMessageResponse{}, []ConversationActivityResponse{}
			return page.metadata(r.Context(), &page, cursor, offset)
		}
		for _, m := range page.Messages {
			if m.Sequence == seq {
				text, part := page.projectMessage(r.Context(), &m, cursor, offset)
				return sectionPart(token, offset, m.MetadataRef, part, m.BodyRef, text)
			}
		}
		for _, a := range page.Activities {
			if a.Sequence == seq {
				text, part := page.projectActivity(r.Context(), &a, cursor, offset)
				return sectionPart(token, offset, a.MetadataRef, part, a.BodyRef, text)
			}
		}
		return nil, ""
	}
	ref, part := body()
	if seq > 0 && review == "" && (ref == nil || ref.Token != token) {
		c.promptFiles(r.Context(), snapshot, &page, "")
		ref, part = body()
	}
	if ref == nil || ref.Token != token || len(part) == 0 {
		envelope.WriteAPIError(w, r, 409, "conflict", "CHAT_SECTION_CHANGED", "Refresh the conversation and open this entry again.", nil)
		return
	}
	envelope.WriteJSON(w, 200, ConversationSectionResponse{ref.Token, offset, part, offset + len(part)})
}

func sectionPart(token string, offset int, metadata *ConversationBodyRef, part string, ref *ConversationBodyRef, text string) (*ConversationBodyRef, string) {
	if metadata != nil && token == metadata.Token {
		return metadata, part
	}
	if ref != nil && ref.Format == "details" {
		return ref, text
	}
	if ref == nil || offset >= len(text) || !utf8.RuneStart(text[offset]) {
		return nil, ""
	}
	part = prefix(text[offset:], sectionBytes)
	if len(part) < len(text)-offset {
		if split := strings.LastIndex(part, "\n\n"); split > sectionBytes/2 {
			part = part[:split+2]
		}
	}
	return ref, part
}
