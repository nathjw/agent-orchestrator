package sessionmanager

import (
	"context"
	"errors"
	"reflect"
	"slices"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/sessionartifacts"
)

var ErrAutomationUnavailable = errors.New("scheduled Chat unavailable")

type unattendedCatalog interface {
	UnattendedCapabilities(context.Context, domain.AgentHarness) ([]ports.PermissionMode, ports.UnattendedChatCapabilities, error)
}

type automationClaims interface {
	GetAutomationRun(context.Context, domain.AutomationRunID) (domain.AutomationRun, bool, error)
	GetAutomationDispatch(context.Context, domain.AutomationRunID) (domain.AutomationVersion, bool, error)
}

func (m *Manager) AutomationAgent(ctx context.Context, id domain.ProjectID, h domain.AgentHarness) domain.AutomationAgent {
	a := domain.AutomationAgent{Harness: h, Unavailable: "Chat is unavailable for this agent on this host", MemoryStatus: "unavailable"}
	project, err := m.loadProject(ctx, id)
	if err != nil || id != "" && (project.ID != string(id) || !project.ArchivedAt.IsZero()) {
		a.Unavailable = "The selected project is unavailable"
		return a
	}
	catalog, ok := m.chat.(unattendedCatalog)
	if !ok || m.agents == nil || !m.chat.SupportsChat(h) {
		return a
	}
	if _, ok := m.agents.Agent(h); !ok {
		return a
	}
	memory := m.LaunchMemories(ctx, project, h)
	a.MemoryStatus, a.MemoryScope, a.MemoryKey = memory.Status, memory.Source, memory.Key
	modes, capabilities, err := catalog.UnattendedCapabilities(ctx, h)
	if err != nil {
		return a
	}
	a.ContinueConversation = capabilities.ContinueConversation
	a.CompactAfterSuccess = capabilities.CompactAfterSuccess
	if !a.CompactAfterSuccess {
		a.CompactionUnavailable = "This Chat driver cannot compact a continued conversation. Turn off compaction to keep the full conversation when supported."
	}
	if !a.ContinueConversation {
		a.ContinuationUnavailable = "This Chat driver cannot verify an exact settled turn in a new workspace with fresh permissions. Start fresh or keep only a file."
	}
	for _, mode := range modes {
		if ports.UnattendedPermission(h, mode) {
			a.ApprovalModes = append(a.ApprovalModes, mode)
		}
	}
	if len(a.ApprovalModes) == 0 {
		a.Unavailable = "No available approval policy can run without asking a person"
	} else {
		a.Unavailable = ""
	}
	return a
}

func (m *Manager) ValidateAutomationAgent(ctx context.Context, a domain.Automation) error {
	choices := m.AutomationAgent(ctx, a.ProjectID, a.Harness)
	if choices.Unavailable != "" {
		return apierr.Invalid("AUTOMATION_AGENT_UNAVAILABLE", choices.Unavailable, nil)
	}
	if a.ContinueConversation && !choices.ContinueConversation {
		return apierr.Invalid("CONTINUATION_UNAVAILABLE", choices.ContinuationUnavailable, nil)
	}
	if a.CompactAfterSuccess && !choices.CompactAfterSuccess {
		return apierr.Invalid("COMPACTION_UNAVAILABLE", choices.CompactionUnavailable, nil)
	}
	if !slices.Contains(choices.ApprovalModes, a.ApprovalMode) {
		return apierr.Invalid("INVALID_AUTOMATION_APPROVAL", "The selected unattended approval policy is unavailable", nil)
	}
	if a.AccountID != "" && (m.agentAccounts == nil || m.agentAccounts.ValidateAccount(ctx, a.Harness, a.AccountID) != nil) {
		return apierr.Invalid("INVALID_AUTOMATION_ACCOUNT", "The selected login is unavailable for this agent", nil)
	}
	if a.UseMemories && (choices.MemoryStatus != "available" || choices.MemoryScope != a.MemoryScope) {
		return apierr.Invalid("AUTOMATION_MEMORIES_CHANGED", "The reviewed memory source is unavailable or changed. Review the source or turn memories off.", nil)
	}
	project, err := m.loadProject(ctx, a.ProjectID)
	if err != nil {
		return ErrAutomationUnavailable
	}
	cfg := ports.SpawnConfig{
		Kind: domain.KindWorker, TaskType: domain.TaskPlanning, ProjectID: a.ProjectID,
		RequestedMode: domain.SessionModeChat, Harness: a.Harness, AgentAccountID: a.AccountID,
		EffortOverride: a.Effort != "" || a.Model != "",
		AgentConfig:    ports.AgentConfig{Model: a.Model, Effort: a.Effort, Permissions: a.ApprovalMode},
	}
	resolved, err := m.resolveAgentConfig(ctx, cfg, project.Config)
	if err != nil || validateSpawnModel(a.Harness, resolved.Model) != nil || resolved.Permissions != a.ApprovalMode {
		return apierr.Invalid("INVALID_AUTOMATION_SETTINGS", "Review the selected model, effort and approval policy", nil)
	}
	if a.ContinueConversation {
		if err := m.validateCheckpointLogin(ctx, a, resolved.Model); err != nil {
			return err
		}
	}
	if err := m.preflightChat(ctx, a.Harness, a.ApprovalMode, m.chatPreflightEnv(cfg, project.Config.Env)); err != nil {
		return apierr.Invalid("AUTOMATION_AGENT_UNAVAILABLE", "Chat preflight failed for the selected agent and policy", nil)
	}
	return nil
}

// Check the effective login even before the first run. An ordinary Chat
// login can support fresh runs without supporting conversation transfer.
func (m *Manager) validateCheckpointLogin(ctx context.Context, a domain.Automation, model string) error {
	account := a.AccountID
	var login string
	if _, managed := domain.AgentAccountProviderFor(a.Harness); managed {
		accounts, ok := m.agentAccounts.(interface {
			CheckpointLogin(context.Context, domain.AgentHarness, string) (string, string, error)
		})
		var err error
		if ok {
			account, login, err = accounts.CheckpointLogin(ctx, a.Harness, a.AccountID)
		}
		if err != nil || account == "" || login == "" {
			return apierr.Invalid("CONTINUATION_UNAVAILABLE", "Continuation requires a verified subscription login. Sign in or turn off continuation to run fresh with an API key.", nil)
		}
	}
	if a.CheckpointHead == nil || a.CheckpointHead.ConversationInput == nil {
		return nil
	}
	ref := a.CheckpointHead.ConversationInput
	if ref.Driver != a.Harness || account != ref.AccountID || model != "" && model != ref.Model ||
		account != "" && !m.checkpointLoginMatches(ctx, a.ID, *ref, login) {
		return apierr.Conflict("CONVERSATION_INCOMPATIBLE", "The retained conversation requires the same agent, login and model. Reset the checkpoint or turn off continuation for file-only runs.", nil)
	}
	return nil
}

func (m *Manager) checkpointLoginMatches(ctx context.Context, id domain.AutomationID, ref domain.ConversationCheckpointRef, login string) bool {
	st, ok := m.store.(interface {
		CheckConversationCheckpoint(context.Context, domain.AutomationID, domain.ConversationCheckpointRef) (string, error)
	})
	if !ok {
		return false
	}
	saved, err := st.CheckConversationCheckpoint(ctx, id, ref)
	return err == nil && saved != "" && login == saved
}

// Compare the complete request before Spawn resolves defaults. A run ID
// alone cannot grant a different account, task, workflow or permission.
func (m *Manager) checkInvocation(ctx context.Context, cfg ports.SpawnConfig) error {
	st, ok := m.store.(automationClaims)
	if !ok || cfg.AutomationRunID == nil {
		return ErrAutomationUnavailable
	}
	run, found, err := st.GetAutomationRun(ctx, *cfg.AutomationRunID)
	if err != nil || !found || run.Revision == nil || !run.Restricted() || run.StopRequested || run.Status != domain.AutomationRunSpawning {
		return ErrAutomationUnavailable
	}
	v, allowed, err := st.GetAutomationDispatch(ctx, run.ID)
	if err != nil || !allowed || v.AutomationID != run.AutomationID || v.Revision != *run.Revision ||
		!domain.RestrictedAutomation(v.Target) || v.Kind != domain.KindWorker || v.Mode != "" ||
		!automation.ValidCheckpointClaim(v, run) || !reflect.DeepEqual(cfg, automation.WorkerConfig(v, run)) || !ports.UnattendedPermission(v.Harness, v.ApprovalMode) {
		return ErrAutomationUnavailable
	}
	return nil
}

func (m *Manager) stopInvocation(ctx context.Context, rec domain.SessionRecord) (domain.SessionRecord, error) {
	if _, err := m.cancelChatLaunch(ctx, rec.ID); err != nil {
		return domain.SessionRecord{}, err
	}
	if err := m.stopOwnedChat(ctx, rec.ID); err != nil {
		return domain.SessionRecord{}, err
	}
	return m.mutateSession(ctx, rec.ID, func(cur *domain.SessionRecord) (bool, error) {
		if !cur.AutomationInvocation || !cur.CreatedAt.Equal(rec.CreatedAt) || cur.AutomationRunID == nil || rec.AutomationRunID == nil || *cur.AutomationRunID != *rec.AutomationRunID {
			return false, domain.ErrSessionChanged
		}
		if cur.IsTerminated {
			return false, nil
		}
		cur.UpdatedAt = m.clock()
		cur.Activity = domain.Activity{State: domain.ActivityExited, LastActivityAt: cur.UpdatedAt}
		cur.IsTerminated = true
		return true, nil
	})
}

func (m *Manager) prepareCheckpoint(ctx context.Context, rec domain.SessionRecord) error {
	st, ok := m.store.(automationClaims)
	if !ok || rec.AutomationRunID == nil {
		return domain.ErrSessionChanged
	}
	run, found, err := st.GetAutomationRun(ctx, *rec.AutomationRunID)
	if err != nil || !found {
		return domain.ErrSessionChanged
	}
	if run.Checkpoint == nil {
		return nil
	}
	reader, ok := m.store.(interface {
		GetAutomation(context.Context, domain.AutomationID) (domain.Automation, bool, error)
		ReadCheckpoint(context.Context, domain.AutomationID, domain.CheckpointRef) ([]byte, error)
	})
	if !ok {
		return ErrAutomationUnavailable
	}
	// A reset or policy change can race a slow checkout. Do not present
	// the old version if the operator has already withdrawn it.
	a, found, err := reader.GetAutomation(ctx, run.AutomationID)
	if err != nil || !found || a.CheckpointHead == nil || a.CheckpointGeneration != run.Checkpoint.Generation ||
		a.CheckpointHead.Status != run.Checkpoint.Status || a.CheckpointHead.Name != run.Checkpoint.Name || !slices.Equal(a.CheckpointHead.Inputs, run.Checkpoint.Inputs) || !reflect.DeepEqual(a.CheckpointHead.ConversationInput, run.Checkpoint.ConversationInput) {
		return domain.ErrSessionChanged
	}
	if len(run.Checkpoint.Inputs) == 0 {
		return nil
	}
	ref := run.Checkpoint.Inputs[0]
	data, err := reader.ReadCheckpoint(ctx, run.AutomationID, ref)
	if err != nil {
		return ErrAutomationUnavailable
	}
	return sessionartifacts.WriteCheckpointInput(rec.Metadata.WorkspacePath, ref, data)
}

// AutomationCompaction checks the current operation before contacting Chat.
func (m *Manager) AutomationCompaction(ctx context.Context, rec domain.SessionRecord, target domain.CompactionTarget, start bool) (string, error) {
	chat, ok := m.chat.(interface {
		AutomationCompaction(context.Context, domain.SessionRecord, domain.CompactionTarget, bool) (string, error)
	})
	st, canRead := m.store.(automationClaims)
	if !ok || !canRead || rec.AutomationRunID == nil {
		return "", domain.ErrSessionChanged
	}
	run, found, err := st.GetAutomationRun(ctx, *rec.AutomationRunID)
	if err != nil {
		return "", err
	}
	if !found || run.StopRequested || run.SessionID == nil || *run.SessionID != rec.ID || run.Status != domain.AutomationRunRunning ||
		run.Checkpoint == nil || run.Checkpoint.Compaction == nil || run.Checkpoint.Compaction.Status != "compacting" ||
		run.Checkpoint.Compaction.OperationID != target.OperationID {
		return "", domain.ErrSessionChanged
	}
	return chat.AutomationCompaction(ctx, rec, target, start)
}
