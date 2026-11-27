package sessionmanager

import (
	"context"
	"fmt"

	"github.com/aoagents/agent-orchestrator/backend/internal/agentlaunch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// NativeContext reads only the daemon-resolved, current native binding. It does
// not resume a provider or accept a path from the desktop.
func (m *Manager) NativeContext(ctx context.Context, id domain.SessionID) (domain.NativeContextSnapshot, error) {
	agent, ref, err := m.inspectionRef(ctx, id)
	return readNativeInspectionContext(ctx, agent, ref, err)
}

func readNativeInspectionContext(ctx context.Context, agent ports.Agent, ref ports.NativeInspectionRequest, err error) (domain.NativeContextSnapshot, error) {
	if err != nil {
		return domain.NativeContextSnapshot{}, err
	}
	if ref.NativeSessionID == "" {
		return domain.NativeContextSnapshot{Source: "unavailable", Sources: []domain.ContextSource{}}, nil
	}
	if reader, ok := agent.(ports.AgentNativeInspectionContextReader); ok {
		return reader.ReadNativeInspectionContext(ctx, ref)
	}
	reader, supported := agent.(ports.AgentNativeContextReader)
	if !supported {
		return domain.NativeContextSnapshot{Source: "unavailable", Sources: []domain.ContextSource{}, Warnings: []string{"The harness does not expose its complete model request. Recorded conversation text is shown separately."}}, nil
	}
	if ref.NativeSessionID == "" {
		return domain.NativeContextSnapshot{Source: "unavailable", Sources: []domain.ContextSource{}}, nil
	}
	return reader.ReadNativeContext(ctx, ref.NativeSessionRef)
}

// NativeTimeline reads existing native history without starting a provider.
func (m *Manager) NativeTimeline(ctx context.Context, id domain.SessionID) (domain.NativeTimelineSnapshot, error) {
	agent, ref, err := m.inspectionRef(ctx, id)
	return readNativeInspectionTimeline(ctx, agent, ref, err)
}

func readNativeInspectionTimeline(ctx context.Context, agent ports.Agent, ref ports.NativeInspectionRequest, err error) (domain.NativeTimelineSnapshot, error) {
	if err != nil {
		return domain.NativeTimelineSnapshot{}, err
	}
	reader, supported := agent.(ports.AgentNativeTimelineReader)
	if !supported || ref.NativeSessionID == "" {
		return domain.NativeTimelineSnapshot{}, nil
	}
	return reader.ReadNativeTimeline(ctx, ref)
}

func (m *Manager) inspectionRef(ctx context.Context, id domain.SessionID) (ports.Agent, ports.NativeInspectionRequest, error) {
	rec, found, err := m.store.GetSession(ctx, id)
	if err != nil {
		return nil, ports.NativeInspectionRequest{}, err
	}
	if !found {
		return nil, ports.NativeInspectionRequest{}, ErrNotFound
	}
	agent, ok := m.agents.Agent(rec.Harness)
	if !ok {
		return nil, ports.NativeInspectionRequest{}, nil
	}
	project, err := m.loadProject(ctx, rec.ProjectID)
	if err != nil {
		return nil, ports.NativeInspectionRequest{}, err
	}
	env, err := m.runtimeEnvChecked(rec.ID, rec.ProjectID, rec.IssueID, project.Config.Env, m.accountOverride(id), rec.Harness)
	if err != nil {
		return nil, ports.NativeInspectionRequest{}, err
	}
	m.applyImportedConfigEnv(ctx, rec, env)
	ref := ports.NativeInspectionRequest{OwnerSessionID: rec.ID, NativeSessionRef: ports.NativeSessionRef{NativeSessionID: rec.Metadata.ProviderConversationID}, WorkspacePath: rec.Metadata.WorkspacePath, DataDir: m.dataDir, Env: env}
	if domain.NormalizeSessionMode(rec.Mode) != domain.SessionModeChat {
		ref.NativeSessionID = rec.Metadata.AgentSessionID
	}
	if configs, ok := agent.(ports.AgentNativeSessionConfigProvider); ok {
		ref.ConfigDir, err = configs.NativeSessionConfigDir(ctx, env)
	}
	return agent, ref, err
}

// NativeReviewContext reads the selected reviewer's native binding, never its worker's.
func (m *Manager) NativeReviewContext(ctx context.Context, id string) (domain.NativeContextSnapshot, error) {
	agent, ref, err := m.reviewInspectionRef(ctx, id)
	return readNativeInspectionContext(ctx, agent, ref, err)
}

// NativeReviewTimeline reads saved reviewer history without admitting agent work.
func (m *Manager) NativeReviewTimeline(ctx context.Context, id string) (domain.NativeTimelineSnapshot, error) {
	agent, ref, err := m.reviewInspectionRef(ctx, id)
	return readNativeInspectionTimeline(ctx, agent, ref, err)
}

func (m *Manager) reviewInspectionRef(ctx context.Context, id string) (ports.Agent, ports.NativeInspectionRequest, error) {
	store, ok := m.store.(interface {
		GetReviewByID(context.Context, string) (domain.Review, bool, error)
	})
	if !ok {
		return nil, ports.NativeInspectionRequest{}, fmt.Errorf("review inspection is unavailable")
	}
	review, found, err := store.GetReviewByID(ctx, id)
	if err != nil {
		return nil, ports.NativeInspectionRequest{}, err
	}
	if !found {
		return nil, ports.NativeInspectionRequest{}, ErrNotFound
	}
	worker, found, err := m.store.GetSession(ctx, review.SessionID)
	if err != nil {
		return nil, ports.NativeInspectionRequest{}, err
	}
	if !found {
		return nil, ports.NativeInspectionRequest{}, ErrNotFound
	}
	agent, ok := m.agents.Agent(domain.AgentHarness(review.Harness))
	if !ok {
		return nil, ports.NativeInspectionRequest{}, nil
	}
	project, err := m.loadProject(ctx, review.ProjectID)
	if err != nil {
		return nil, ports.NativeInspectionRequest{}, err
	}
	// Reviewers launch with project environment, not the worker's account/import overrides.
	env := agentlaunch.MergeEnv(project.Config.Env, nil)
	ref := ports.NativeInspectionRequest{OwnerSessionID: domain.SessionID(review.ID), NativeSessionRef: ports.NativeSessionRef{NativeSessionID: review.ProviderConversationID}, WorkspacePath: worker.Metadata.WorkspacePath, DataDir: m.dataDir, Env: env}
	if review.InterfaceMode != domain.ReviewerInterfaceChat {
		ref.NativeSessionID = review.AgentSessionID
	}
	if configs, ok := agent.(ports.AgentNativeSessionConfigProvider); ok {
		ref.ConfigDir, err = configs.NativeSessionConfigDir(ctx, env)
	}
	return agent, ref, err
}
