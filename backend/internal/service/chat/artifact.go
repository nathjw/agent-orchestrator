package chat

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// SetArtifactRegistrar wires retention to the same operation shell and native
// tool callers use. Reports carry references only and never publish previews.
func (s *Service) SetArtifactRegistrar(register func(context.Context, domain.SessionID, domain.ArtifactPresentInput) (domain.ArtifactPresentResult, error)) {
	s.registerArtifact = register
}
