package controllers

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	workqueuesvc "github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
)

type PromptImageQuery struct {
	Sequence int64  `query:"sequence" required:"true" minimum:"1"`
	Token    string `query:"token" required:"true" minLength:"64" maxLength:"64" description:"Exact message and attachment revision from the mobile page."`
}
type PromptAttachmentQuery struct {
	Sequence int64  `query:"sequence" required:"true" minimum:"1"`
	Token    string `query:"token" required:"true" minLength:"64" maxLength:"64" description:"Exact message and attachment revision from the mobile page."`
	ReviewID string `query:"reviewId,omitempty" maxLength:"128" description:"Reviewer conversation on this session, for inline reviewer images only."`
}

type PromptFileResponse struct {
	Name      string           `json:"name"`
	MimeType  string           `json:"mimeType"`
	Bytes     int64            `json:"bytes"`
	Identity  string           `json:"identity"`
	Token     string           `json:"token,omitempty"`
	ProjectID domain.ProjectID `json:"projectId"`
	CreatedAt time.Time        `json:"createdAt"`
	Opening   bool             `json:"opening,omitempty"`
	Ordinal   int              `json:"ordinal,omitempty" minimum:"1" description:"One-based attachment position of an extracted inline image, including staged files and excluding excerpts."`
}

func promptFooter(files []attachmentstore.PromptFile, opening bool) string {
	header := "Attached files (read these files in the workspace"
	if opening {
		header += " for context"
	}
	header += "):"
	for _, f := range files {
		header += "\n- " + f.Path
	}
	return header
}

type promptSource struct {
	file   attachmentstore.PromptFile
	inline []byte
}
type queuePrompts interface {
	PromptFiles(context.Context, domain.SessionRecord, domain.ConversationMessage) ([]attachmentstore.PromptFile, string, string)
}

func rasterType(mime string) string {
	switch strings.ToLower(strings.TrimSpace(strings.SplitN(mime, ";", 2)[0])) {
	case "image/png":
		return "image/png"
	case "image/jpg", "image/jpeg":
		return "image/jpeg"
	case "image/webp":
		return "image/webp"
	case "image/gif":
		return "image/gif"
	}
	return ""
}

func inlineImage(b ports.ChatContent, i int) (promptSource, bool) {
	mime := rasterType(b.MIMEType)
	if b.Type != "image" || b.URI != "" || b.Internal || mime == "" || len(b.Data) > base64.StdEncoding.EncodedLen(maxConversationImageBytes) {
		return promptSource{}, false
	}
	data, err := base64.StdEncoding.DecodeString(b.Data)
	if err != nil || len(data) == 0 || len(data) > maxConversationImageBytes || http.DetectContentType(data) != mime {
		return promptSource{}, false
	}
	ext := extensionForMimeType(mime)
	name := b.Name
	if name == "" {
		name = fmt.Sprintf("Image %d%s", i+1, ext)
	}
	return promptSource{file: attachmentstore.Uploaded("", name, mime, ext, data), inline: data}, true
}

// Project from the same stored rows for both listing and download. The token
// is a comparison value, never a path, credential or independent read grant.
func (c *ConversationsController) promptFiles(ctx context.Context, s chatsvc.Snapshot, p *ConversationSnapshotResponse, want string) *promptSource {
	if c.Sessions == nil || c.Renders == nil || s.Conversation.ID == "" {
		return nil
	}
	// Reviewer snapshots resolve the owning session via the review record.
	// Their inline delivery is authoritative, never the lead's upload receipts.
	review := p.ReviewID != ""
	if review {
		if s.Conversation.Scope != domain.ConversationScopeReview || (s.Conversation.ReviewID != "" && s.Conversation.ReviewID != p.ReviewID) || (s.Conversation.SessionID != "" && s.Conversation.SessionID != s.SessionID) {
			return nil
		}
	} else if s.Conversation.Scope == domain.ConversationScopeReview || s.Conversation.ReviewID != "" || s.Conversation.SessionID != s.SessionID {
		return nil
	}
	owner, err := c.Sessions.GetRecord(ctx, s.SessionID)
	if err != nil || owner.ID != s.SessionID || owner.CreatedAt.IsZero() || owner.ProjectID != s.Conversation.ProjectID ||
		(owner.IsStandalone() && (owner.Kind != domain.KindWorker || owner.TaskParentID != "")) {
		return nil
	}
	var selected *promptSource
	project := func(msg domain.ConversationMessage, kind string, content *[]ConversationContentSummaryResponse) (string, []PromptFileResponse) {
		text := msg.Text
		var files []attachmentstore.PromptFile
		opening := false
		original, version := text, ""
		if queue, ok := c.Queue.(queuePrompts); ok && !review && msg.MessageMetadata != nil {
			files, original, version = queue.PromptFiles(ctx, owner, msg)
			opening = len(files) > 0
		}
		if !review && len(files) == 0 && msg.Origin == domain.MessageOriginHuman && msg.Revision == 0 && strings.Contains(text, ".ao/attachments/") {
			if msg.ClientMessageID != "" {
				files = c.Renders.Prompt(ctx, owner, "send:"+msg.ClientMessageID, text)
			} else if msg.TurnID != "" {
				files = c.Renders.Prompt(ctx, owner, "turn:"+msg.TurnID, text)
				opening = len(files) > 0
			}
			original = text
			if len(files) > 0 && files[0].BriefBytes > 0 && files[0].BriefBytes <= len(text) {
				opening = true
				original = text[:files[0].BriefBytes]
			}
		}
		var out []PromptFileResponse
		add := func(src promptSource, index, ordinal int) {
			a := src.file.Saved
			d := PromptFileResponse{Name: a.Name, MimeType: a.MimeType, Bytes: a.Bytes, Identity: a.Path, CreatedAt: owner.CreatedAt, ProjectID: owner.ProjectID, Opening: opening}
			if src.inline != nil {
				d.Ordinal = ordinal
			}
			if msg.ID != "" && msg.Sequence > 0 && a.Bytes > 0 && a.Bytes <= attachmentstore.MaxFileBytes {
				pin, _ := json.Marshal([]any{owner.ID, p.ReviewID, s.Conversation.ID, s.Conversation.ActiveBranchID, kind, msg.ID, msg.Sequence, msg.Revision, msg.Origin, msg.TurnID, msg.ClientMessageID, msg.Text, version, index, ordinal, src.file.Path, d})
				d.Token = fmt.Sprintf("%x", sha256.Sum256(pin))
				if want == d.Token {
					selected = &src
				}
			}
			out = append(out, d)
		}
		if len(files) > 0 {
			if !strings.HasPrefix(msg.Text, original) {
				return text, nil
			}
			footer := promptFooter(files, opening)
			if original == footer {
				text = ""
			} else if body, ok := strings.CutSuffix(original, "\n\n"+footer); ok {
				text = body
			} else {
				return text, nil
			}
			text += msg.Text[len(original):]
			for i, f := range files {
				add(promptSource{file: f}, i, i+1)
			}
		}
		// Native images live in the durable delivery itself. Never resolve URIs.
		if msg.Origin == domain.MessageOriginHuman && msg.DeliveryContentJSON != "" && len(*content) > 0 {
			var blocks []ports.ChatContent
			if json.Unmarshal([]byte(msg.DeliveryContentJSON), &blocks) == nil {
				var keep []ConversationContentSummaryResponse
				// Count visible attachments only. Text and internal replay blocks
				// have no summary, and quotes are displayed outside the disclosure.
				ordinal := len(out)
				for i, b := range blocks {
					if src, ok := inlineImage(b, i); ok {
						ordinal++
						add(src, i, ordinal)
						continue
					}
					summaries := contentSummaries([]ports.ChatContent{b})
					keep = append(keep, summaries...)
					if b.Type != "excerpt" {
						ordinal += len(summaries)
					}
				}
				*content = keep
			}
		}
		return text, out
	}
	for i, m := range s.Messages {
		if m.Role != domain.MessageRoleUser || m.Streaming {
			continue
		}
		row := &p.Messages[i]
		row.Text, row.PromptFiles = project(m, "message", &row.Content)
		row.HasStoredText = len(row.PromptFiles) > 0 && strings.TrimSpace(m.Text) != ""
	}
	for i, a := range s.Activities {
		row := &p.Activities[i]
		if a.Kind != domain.ActivityKindSystem || row.Detail["event"] != "steer" || row.Detail["origin"] != "human" {
			continue
		}
		var steer struct {
			Text, ClientMessageID, SourceTurnID string
			Content                             json.RawMessage
		}
		if json.Unmarshal(a.Detail, &steer) != nil {
			continue
		}
		msg := domain.ConversationMessage{ID: a.ID, TurnID: steer.SourceTurnID, Sequence: a.Sequence, Revision: a.Revision, Text: steer.Text, ClientMessageID: steer.ClientMessageID, Origin: domain.MessageOriginHuman, DeliveryContentJSON: string(steer.Content)}
		row.Detail["text"], row.PromptFiles = project(msg, "activity", &row.Content)
	}
	return selected
}

func (c *ConversationsController) readPrompt(w http.ResponseWriter, r *http.Request, imageOnly bool) {
	w.Header().Set("Cache-Control", "no-store")
	q, err := url.ParseQuery(r.URL.RawQuery)
	seq, e := strconv.ParseInt(q.Get("sequence"), 10, 54)
	token := q.Get("token")
	_, invalid := hex.DecodeString(token)
	review := q.Get("reviewId")
	code := "CHAT_ATTACHMENT_"
	fields := 2
	if imageOnly {
		code = "CHAT_IMAGE_"
	} else if review != "" && len(review) <= 128 && len(q["reviewId"]) == 1 {
		fields++
	}
	if err != nil || e != nil || seq < 1 || len(q) != fields || len(q["sequence"]) != 1 || len(q["token"]) != 1 || len(token) != 64 || invalid != nil || r.ContentLength != 0 {
		envelope.WriteAPIError(w, r, 400, "validation", code+"INVALID", "Invalid attachment reference.", nil)
		return
	}
	ctx, id := r.Context(), sessionID(r)
	var snapshot func() (chatsvc.Snapshot, error)
	if review != "" {
		svc, ok := c.reviewService(w, r)
		if !ok {
			return
		}
		snapshot = func() (chatsvc.Snapshot, error) { return svc.SnapshotPageForReview(ctx, review, seq+1, 1) }
	} else if svc, ok := c.Svc.(pagedConversationService); ok {
		snapshot = func() (chatsvc.Snapshot, error) { return svc.SnapshotPage(ctx, id, seq+1, 0, 1) }
	} else {
		envelope.WriteAPIError(w, r, 501, "unsupported", code+"UNSUPPORTED", "Attachment reads unavailable.", nil)
		return
	}
	lookup := func() *promptSource {
		s, err := snapshot()
		if err != nil || s.SessionID != id {
			return nil
		}
		// The page limit counts messages, not activities or extra turn prompts.
		// Check only this sequence on both sides of the attachment read.
		s.Messages = atSequence(s.Messages, seq, func(m domain.ConversationMessage) int64 { return m.Sequence })
		s.Activities = atSequence(s.Activities, seq, func(a domain.ConversationActivity) int64 { return a.Sequence })
		if len(s.Messages)+len(s.Activities) != 1 {
			return nil
		}
		p := conversationPageResponse(s, true)
		p.ReviewID = review
		return c.promptFiles(ctx, s, &p, token)
	}
	changed := func() {
		envelope.WriteAPIError(w, r, 409, "conflict", code+"CHANGED", "Refresh the conversation and select the attachment again.", nil)
	}
	src := lookup()
	if src == nil || imageOnly && rasterType(src.file.Saved.MimeType) == "" {
		changed()
		return
	}
	var file workqueuesvc.AttachmentSnapshot
	if data := src.inline; data == nil {
		stream, err := c.Renders.ReadPrompt(ctx, id, src.file)
		if errors.Is(err, fs.ErrInvalid) {
			changed()
			return
		}
		if err != nil {
			envelope.WriteAPIError(w, r, 404, "not_found", code+"MISSING", "Original attachment unavailable.", nil)
			return
		}
		defer stream.Close()
		if mime := rasterType(src.file.Saved.MimeType); mime != "" && stream.Type != mime || ctx.Err() != nil || lookup() == nil {
			changed()
			return
		}
		file = workqueuesvc.AttachmentSnapshot{Stream: stream, Fingerprint: stream.Fingerprint}
	} else {
		fingerprint, ok := src.file.Saved.VerifiedFingerprint(data)
		if !ok || http.DetectContentType(data) != rasterType(src.file.Saved.MimeType) || ctx.Err() != nil || lookup() == nil {
			changed()
			return
		}
		file = workqueuesvc.AttachmentSnapshot{Content: data, Fingerprint: fingerprint}
	}
	if err := writeAttachment(w, r, file); err != nil {
		if errors.Is(err, fs.ErrInvalid) {
			changed()
			return
		}
		envelope.WriteErrorWithCode(w, r, err, code+"FAILED", "Unable to read the original attachment")
	}
}

// Keep the service's backing slices intact, including any cached neighbours.
func atSequence[T any](rows []T, seq int64, sequence func(T) int64) []T {
	var out []T
	for _, row := range rows {
		if sequence(row) == seq {
			out = append(out, row)
		}
	}
	return out
}
