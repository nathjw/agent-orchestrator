package controllers

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apispec"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
)

// GitHubIdentityService resolves the account used by the daemon's SCM provider.
type GitHubIdentityService interface {
	Login(ctx context.Context) string
}

// GitHubStatusResponse identifies the human account used for repository activity.
type GitHubStatusResponse struct {
	Login string `json:"login,omitempty" description:"GitHub username resolved by the daemon SCM provider; absent when it could not be resolved."`
}

// GitHubController serves the daemon SCM identity.
type GitHubController struct {
	Svc GitHubIdentityService
}

// Register mounts the identity route on the supplied router.
func (c *GitHubController) Register(r chi.Router) {
	r.Get("/github/status", c.status)
}

func (c *GitHubController) status(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, http.MethodGet, "/api/v1/github/status")
		return
	}
	envelope.WriteJSON(w, http.StatusOK, GitHubStatusResponse{Login: c.Svc.Login(r.Context())})
}
