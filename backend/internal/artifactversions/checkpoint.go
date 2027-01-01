package artifactversions

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/sessionartifacts"
)

// PinCheckpoint binds the validated bytes to the ordinary artifact version.
// A stale metadata cache hit or a racing edit cannot substitute other bytes.
func (c *Capturer) PinCheckpoint(ctx context.Context, sess domain.SessionRecord, name string) (*domain.CheckpointPin, error) {
	dir := sessionartifacts.Dir(c.dataDir, sess.ID)
	if !filepath.IsLocal(string(sess.ID)) || sess.ID == "." || strings.ContainsAny(string(sess.ID), "/\\:") ||
		dir == "" || dir != sess.Metadata.ArtifactDir || !sess.AutomationInvocation || sess.AutomationRunID == nil || sess.IsTerminated {
		return nil, domain.ErrSessionChanged
	}
	data, err := sessionartifacts.ReadCheckpointOutput(dir, name)
	if err != nil {
		return nil, err
	}
	sum, err := c.Snapshot(ctx, sess, name)
	if err != nil {
		return nil, err
	}
	versions, err := c.List(ctx, sess.ID, name)
	if err != nil {
		return nil, err
	}
	if len(versions) == 0 || versions[0].SHA256 != sum {
		return nil, domain.ErrArtifactUnsettled
	}
	v := versions[0]
	ref := domain.CheckpointRef{Name: name, RunID: *sess.AutomationRunID, SessionID: sess.ID, Version: v.Version, SHA256: v.SHA256, Size: v.Size}
	if !ref.Matches(data) {
		return nil, sessionartifacts.ErrNotRegistrable
	}
	return &domain.CheckpointPin{Ref: ref, Content: data}, nil
}
