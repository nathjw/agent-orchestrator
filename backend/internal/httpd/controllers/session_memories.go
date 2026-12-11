package controllers

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apispec"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/aoagents/agent-orchestrator/backend/internal/preview"
)

func (c *SessionsController) sessionMemoryContext(ctx context.Context, id domain.SessionID) (SessionMemoryContextResponse, error) {
	sess, err := c.Svc.GetRecord(ctx, id)
	if err != nil {
		return SessionMemoryContextResponse{}, err
	}
	out := SessionMemoryContextResponse{WorkspacePath: sess.Metadata.WorkspacePath}
	if sess.ProjectID != "" {
		if c.Projects == nil {
			return out, apierr.Unavailable("MEMORY_CONFIG_UNAVAILABLE", "Project memory configuration is unavailable")
		}
		project, err := c.Projects.Get(ctx, sess.ProjectID)
		if err != nil {
			return out, err
		}
		if project.Project == nil || project.Project.Config == nil {
			return out, apierr.Unavailable("MEMORY_CONFIG_UNAVAILABLE", "Project memory configuration is unavailable")
		}
		out.Directory = project.Project.Config.MemoryDirectory
	}
	if out.Directory == "" && c.MemorySettings != nil {
		settings, err := c.MemorySettings.Get(ctx)
		if err != nil {
			return out, err
		}
		out.Directory = settings.MemoryDirectory
	}
	return out, nil
}

func (c *SessionsController) memoryContext(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, http.MethodGet, "/api/v1/sessions/{sessionId}/memory-context")
		return
	}
	out, err := c.sessionMemoryContext(r.Context(), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	envelope.WriteJSON(w, http.StatusOK, out)
}

const maxMemoryFileBytes = 1 << 20

func (c *SessionsController) memoryFile(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, http.MethodGet, "/api/v1/sessions/{sessionId}/memory-file")
		return
	}
	config, err := c.sessionMemoryContext(r.Context(), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	name := r.URL.Query().Get("path")
	if !filepath.IsAbs(name) {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "validation", "MEMORY_PATH_INVALID", "Memory path must be absolute", nil)
		return
	}
	notFound := func() {
		envelope.WriteAPIError(w, r, http.StatusNotFound, "not_found", "MEMORY_FILE_NOT_FOUND", "Memory file is unavailable in the configured memory folder", nil)
	}
	if !filepath.IsAbs(config.Directory) {
		notFound()
		return
	}
	rel, err := filepath.Rel(config.Directory, name)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		notFound()
		return
	}
	// Rooted opening refuses symlink escapes and non-regular files, including
	// FIFOs, without a check/open race or an unbounded blocking open.
	file, info, _, err := preview.OpenWorkspaceFile(config.Directory, filepath.ToSlash(rel))
	if err != nil {
		notFound()
		return
	}
	defer func() { _ = file.Close() }()
	invalid := func(message string) {
		envelope.WriteAPIError(w, r, http.StatusUnprocessableEntity, "validation", "MEMORY_FILE_INVALID", message, nil)
	}
	if info.Size() > maxMemoryFileBytes {
		invalid("Memory file exceeds the 1 MiB viewing limit")
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, maxMemoryFileBytes+1))
	if err != nil {
		notFound()
		return
	}
	if len(data) > maxMemoryFileBytes {
		invalid("Memory file exceeds the 1 MiB viewing limit")
		return
	}
	if !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
		invalid("Memory file must contain UTF-8 text")
		return
	}
	envelope.WriteJSON(w, http.StatusOK, MemoryFileResponse{Path: name, Content: string(data)})
}
