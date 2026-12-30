package controllers

import (
	"net/http"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apispec"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
)

// stageAttachments writes files into a live session's worktree and answers with
// the paths the caller should name in the message it sends next.
//
// Two steps rather than one field on the send body, because the transport is the
// path and not the bytes: a conversation carries text, and a file reaches the
// agent by being a file the agent can open. Staging separately also means a write
// that fails is reported before any message claiming to carry an attachment is
// recorded — the timeline never shows an attachment that is not on disk.
//
// The caps and blocked-type rules are the spawn ones, unchanged: this is the
// same operation against a session that already exists.
func (c *SessionsController) stageAttachments(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/sessions/{sessionId}/attachments")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSpawnBodyBytes)

	var in StageSessionAttachmentsRequest
	if err := decodeJSON(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request",
			"INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	if len(in.Attachments) == 0 {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request",
			"ATTACHMENTS_REQUIRED", "attachments is required", nil)
		return
	}
	attachments, attachErr := decodeSpawnAttachments(in.Attachments)
	if attachErr != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request",
			attachErr.code, attachErr.message, nil)
		return
	}

	id := sessionID(r)
	var owner domain.SessionRecord
	if in.ClientMessageID != "" {
		if len(in.ClientMessageID) > 128 || len(in.Prompt) > 102400 || len(in.Names) != len(attachments) || c.Attachments == nil {
			envelope.WriteAPIError(w, r, 400, "validation", "INVALID_ATTACHMENT_BINDING", "Invalid attachment binding", nil)
			return
		}
		var err error
		owner, err = c.Svc.GetRecord(r.Context(), id)
		if err != nil {
			envelope.WriteError(w, r, err)
			return
		}
	}
	paths, err := c.Svc.StageAttachments(r.Context(), id, attachments)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	if in.ClientMessageID != "" {
		if len(paths) != len(attachments) || owner.ID != id {
			envelope.WriteAPIError(w, r, 409, "conflict", "ATTACHMENT_BINDING_CHANGED", "Attachment staging changed", nil)
			return
		}
		files := make([]attachmentstore.PromptFile, len(paths))
		for i, path := range paths {
			a := attachments[i]
			files[i] = attachmentstore.Uploaded(path, in.Names[i], strings.ToLower(strings.TrimSpace(in.Attachments[i].MimeType)), a.Ext, a.Data)
		}
		text := in.Prompt
		if strings.TrimSpace(text) == "" {
			text = ""
		} else {
			text += "\n\n"
		}
		text += promptFooter(files, false)
		if err := c.Attachments.SavePrompt(r.Context(), owner, "send:"+in.ClientMessageID, text, files); err != nil {
			envelope.WriteError(w, r, err)
			return
		}
	}
	envelope.WriteJSON(w, http.StatusCreated, StageSessionAttachmentsResponse{
		Bound:     in.ClientMessageID != "",
		SessionID: id,
		Paths:     paths,
	})
}
