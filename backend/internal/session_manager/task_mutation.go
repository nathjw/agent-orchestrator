package sessionmanager

import (
	"context"
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// mutateSession records a small, synchronous state change. Production storage
// reads and reduces under task ownership in one transaction. The fallback keeps
// lightweight manager fakes usable and never retries an already stale record.
func (m *Manager) mutateSession(ctx context.Context, id domain.SessionID, mutate func(*domain.SessionRecord) (bool, error)) (domain.SessionRecord, error) {
	if store, ok := m.store.(interface {
		MutateSessionRecord(context.Context, domain.SessionID, func(*domain.SessionRecord) (bool, error)) (domain.SessionRecord, error)
	}); ok {
		return store.MutateSessionRecord(ctx, id, mutate)
	}
	for attempt := 0; attempt < 4; attempt++ {
		rec, err := m.getRecord(ctx, id)
		if err != nil {
			return rec, err
		}
		changed, err := mutate(&rec)
		if err != nil || !changed {
			return rec, err
		}
		if err := m.store.UpdateSession(ctx, rec); errors.Is(err, domain.ErrSessionChanged) {
			continue
		} else if err != nil {
			return rec, err
		}
		return m.getRecord(ctx, id)
	}
	return domain.SessionRecord{}, domain.ErrSessionChanged
}

// publishTUIProvider changes provider-owned fields only. A callback or user edit
// during process I/O cannot be replaced by the preflight record.
func (m *Manager) publishTUIProvider(ctx context.Context, desired domain.SessionRecord, options domain.AgentLaunchOptions) (domain.SessionRecord, error) {
	mutate := func(current *domain.SessionRecord) (bool, error) {
		if current.IsTerminated || domain.NormalizeSessionMode(current.Mode) != domain.SessionModeTUI {
			return false, domain.ErrSessionChanged
		}
		current.Harness = desired.Harness
		current.Activity = desired.Activity
		current.UpdatedAt = desired.UpdatedAt
		dst, src := &current.Metadata, desired.Metadata
		dst.RuntimeHandleID, dst.RuntimeLaunchID, dst.AgentSessionIDLaunchID = src.RuntimeHandleID, src.RuntimeLaunchID, src.AgentSessionIDLaunchID
		dst.AgentSessionID, dst.NativeTranscriptPath, dst.NativeIdentityObservedAt = src.AgentSessionID, src.NativeTranscriptPath, src.NativeIdentityObservedAt
		dst.Model, dst.Effort = src.Model, src.Effort
		dst.LatestUserPrompt, dst.LatestAssistantUpdate = src.LatestUserPrompt, src.LatestAssistantUpdate
		dst.ConversationCheckpointState, dst.ConversationCheckpointGeneration = src.ConversationCheckpointState, src.ConversationCheckpointGeneration
		dst.ConversationCheckpointNativeID, dst.ConversationCheckpointTurnID, dst.ConversationCheckpointUnsettled = src.ConversationCheckpointNativeID, src.ConversationCheckpointTurnID, src.ConversationCheckpointUnsettled
		return true, nil
	}
	if store, ok := m.store.(interface {
		MutateSessionRecordWithLaunchOptions(context.Context, domain.SessionID, func(*domain.SessionRecord) (bool, error), domain.AgentLaunchOptions) (domain.SessionRecord, error)
	}); ok {
		return store.MutateSessionRecordWithLaunchOptions(ctx, desired.ID, mutate, options)
	}
	if store, ok := m.store.(launchOptionsStore); ok {
		current, err := m.getRecord(ctx, desired.ID)
		if err != nil {
			return current, err
		}
		if _, err = mutate(&current); err != nil {
			return current, err
		}
		if err := store.UpdateSessionWithLaunchOptions(ctx, current, options); err != nil {
			return current, err
		}
		return m.getRecord(ctx, desired.ID)
	}
	return m.mutateSession(ctx, desired.ID, mutate)
}
