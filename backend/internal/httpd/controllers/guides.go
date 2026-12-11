package controllers

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/aoagents/agent-orchestrator/backend/internal/skillassets"
)

// GuidesController serves the daemon build's static guide catalog, not arbitrary files.
type GuidesController struct{}

// Register mounts the read-only guide catalog and topic routes.
func (c *GuidesController) Register(r chi.Router) {
	r.Get("/guides", c.list)
	r.Get("/guides/{topic}", c.read)
}

func guideSummary(g skillassets.Guide) GuideSummary {
	return GuideSummary{Topic: g.Topic, Title: g.Title, When: g.When, Revision: g.Revision}
}

func (c *GuidesController) list(w http.ResponseWriter, r *http.Request) {
	guides, err := skillassets.Guides(r.Context())
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	result := GuideListResponse{Guides: make([]GuideSummary, 0, len(guides))}
	for _, g := range guides {
		result.Guides = append(result.Guides, guideSummary(g))
	}
	envelope.WriteJSON(w, http.StatusOK, result)
}

func (c *GuidesController) read(w http.ResponseWriter, r *http.Request) {
	guide, err := skillassets.ReadGuide(r.Context(), chi.URLParam(r, "topic"))
	if errors.Is(err, skillassets.ErrGuideNotFound) {
		err = apierr.NotFound("GUIDE_NOT_FOUND", "Unknown guide topic; run ao guide to list available topics")
	}
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, GuideResponse{GuideSummary: guideSummary(guide), Content: guide.Content})
}
