package sessionmanager

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// AgentRevision binds one process to its original session and scope. Chat
// controllers have no terminal launch ID. Keep their private generation off
// the wire and keep the revision stable when that same controller exits.
func AgentRevision(r domain.SessionRecord) string {
	generation := r.Metadata.RuntimeLaunchID
	if domain.NormalizeSessionMode(r.Mode) == domain.SessionModeChat {
		generation = r.Metadata.ControllerGeneration
	}
	if generation == "" {
		return ""
	}
	data, _ := json.Marshal([]any{r.ProjectID, r.TaskParentID, r.ID, r.CreatedAt.UTC().Format(time.RFC3339Nano), r.Kind,
		r.Mode, r.Harness, generation})
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

type agentRevisionKey struct{}

// WithAgentRevision carries an optional precondition through the existing
// lifecycle paths, including their operation leases.
func WithAgentRevision(ctx context.Context, revision string) context.Context {
	return context.WithValue(ctx, agentRevisionKey{}, revision)
}

func ExpectedAgentRevision(ctx context.Context) string {
	value, _ := ctx.Value(agentRevisionKey{}).(string)
	return value
}

func checkAgentRevision(ctx context.Context, rec domain.SessionRecord) error {
	if expected := ExpectedAgentRevision(ctx); expected != "" && (expected != AgentRevision(rec) ||
		rec.ExecutionBlocked() || rec.WorkQueueCancelled || rec.IsTerminated || rec.ProvisionState.IsProvisioning()) {
		return domain.ErrTaskChanged
	}
	return nil
}
