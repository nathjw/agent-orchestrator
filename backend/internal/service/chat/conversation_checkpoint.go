package chat

import (
	"context"
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type conversationCheckpointStore interface {
	ListAgentAccounts(context.Context) ([]domain.AgentAccount, error)
	AutomationConversation(context.Context, domain.AutomationRunID, domain.SessionID, domain.AgentHarness, string) (*domain.ConversationSource, string, error)
	BindAutomationConversation(context.Context, domain.AutomationRunID, domain.SessionID, domain.ConversationBinding) error
}

func checkpointCapable(driver ports.ChatDriver, caps ports.ChatCapabilities) bool {
	_, ok := driver.(ports.ChatIsolatedForker)
	return ok && caps.Has(ports.ChatCapabilityConversationCheckpoint) && caps.Has(ports.ChatCapabilityFork)
}

// Read the saved identity for the actual session binding. The account home
// can change logins between scheduler validation and provider startup.
func savedCheckpointLogin(ctx context.Context, st conversationCheckpointStore, h domain.AgentHarness, id string) (string, error) {
	p, managed := domain.AgentAccountProviderFor(h)
	if !managed || id == domain.DeviceAgentAccountID(p) {
		return "", nil
	}
	accounts, err := st.ListAgentAccounts(ctx)
	if err != nil {
		return "", err
	}
	for _, account := range accounts {
		if account.ID != id || account.Provider != p || account.Device() {
			continue
		}
		if fingerprint := domain.CheckpointLoginFingerprint(account.Email); fingerprint != "" {
			return fingerprint, nil
		}
	}
	return "", ports.ErrAgentAccountUnknown
}

// Keep first-controller admission and the new session's settings. Never use
// Resume, a current-context fallback, a workspace copy or an AO handoff note.
func (s *Service) startCheckpoint(ctx context.Context, driver ports.ChatDriver, rec domain.SessionRecord, cfg ports.ChatStartConfig, compact bool) (ports.ChatConversation, error) {
	st, ok := s.store.(conversationCheckpointStore)
	if !ok {
		return nil, ports.ErrChatCapabilityUnavailable
	}
	run := *rec.AutomationRunID
	src, account, err := st.AutomationConversation(ctx, run, rec.ID, rec.Harness, cfg.Model)
	if err != nil {
		return nil, err
	}
	cfg.ExpectedCheckpointLogin, err = savedCheckpointLogin(ctx, st, rec.Harness, account)
	if err != nil {
		return nil, err
	}
	cfg.VerifyCheckpoint = true
	cfg.Source = src
	var conv ports.ChatConversation
	if src == nil {
		conv, err = driver.Start(ctx, cfg)
	} else {
		anchor := src.ProviderTurnID
		if rec.Harness == domain.HarnessCodex {
			anchor = domain.CodexNativeTurnID(anchor)
		}
		conv, err = driver.(ports.ChatIsolatedForker).ForkIntoHost(ctx, src.ProviderConversationID, anchor, cfg)
	}
	if err != nil {
		return nil, err
	}
	identity, ok := conv.(ports.ChatCheckpointIdentity)
	b := domain.ConversationBinding{ProviderConversationID: conv.ProviderConversationID(), AccountID: account}
	if src != nil {
		b.InputHistoryDigest = src.HistoryDigest
	}
	if ok {
		b.Identity, b.Model = identity.CheckpointIdentity()
	}
	_, canCompact := conv.(ports.ChatCompactor)
	if compact && (!canCompact || !conv.Capabilities().Has(ports.ChatCapabilityCompaction)) {
		err = ErrCompactionUnsupported
	} else if !checkpointCapable(driver, conv.Capabilities()) || conversationReconnectedLive(conv) || b.ProviderConversationID == "" || b.Identity == "" || b.Model == "" ||
		cfg.ExpectedCheckpointLogin != "" && b.Identity != cfg.ExpectedCheckpointLogin ||
		cfg.Model != "" && cfg.Model != b.Model || src != nil && (b.ProviderConversationID == src.ProviderConversationID || b.Identity != src.Identity || b.Model != src.Model) {
		err = domain.ErrCheckpointMissing
	} else {
		err = st.BindAutomationConversation(ctx, run, rec.ID, b)
	}
	if err != nil {
		_ = cleanupUnpublishedConversation(conv, true)
		return nil, err
	}
	return conv, nil
}

// AutomationCompaction never wakes or resumes a worker. Only the original
// controller can dispatch. On a later pass we may read the surviving host,
// but may never send another compact/start for an uncertain operation.
func (s *Service) AutomationCompaction(ctx context.Context, rec domain.SessionRecord, target domain.CompactionTarget, start bool) (string, error) {
	if !rec.AutomationInvocation || rec.AutomationRunID == nil || rec.IsTerminated || rec.Metadata.ProviderConversationID != target.Source.ProviderConversationID {
		return "", domain.ErrSessionChanged
	}
	c, err := s.Controller(rec.ID)
	if !start {
		if err == nil && c.State() != ports.ChatControllerStopped {
			if !c.scheduledOwnerMatches(rec) || c.conv.ProviderConversationID() != target.Source.ProviderConversationID {
				return "", domain.ErrSessionChanged
			}
			if verifier, ok := c.conv.(ports.ChatCompactionVerifier); ok && target.CompletedTurnID != "" {
				return verifier.VerifyCompaction(ctx, target.Source)
			}
			return target.CompletedTurnID, nil
		}
		// Local events identify the expected turn, but do not attest to
		// the login or the full native history inherited by the next fork.
		driver, err := s.drivers.Driver(rec.Harness)
		if err != nil {
			return "", err
		}
		probe, ok := driver.(ports.ChatCompactionRecovery)
		if !ok {
			return "", ports.ErrChatRecoveryInconclusive
		}
		return probe.RecoverCompaction(ctx, rec.ID, s.dataDir, rec.Metadata.WorkspacePath, target.Source)
	}
	if err != nil || !c.scheduledOwnerMatches(rec) || c.conv.ProviderConversationID() != target.Source.ProviderConversationID ||
		c.Settings().ApprovalMode != rec.Metadata.Permissions || !launchApprovalMatches(ctx, rec.Harness, c.conv, rec.Metadata.Permissions, true) {
		return "", domain.ErrSessionChanged
	}
	identity, ok := c.conv.(ports.ChatCheckpointIdentity)
	if !ok {
		return "", domain.ErrSessionChanged
	}
	if login, model := identity.CheckpointIdentity(); login != target.Source.Identity || model != target.Source.Model {
		return "", domain.ErrSessionChanged
	}
	_, err = c.compact(ctx, &CompactionTarget{ConversationID: target.ConversationID, ActiveBranchID: target.BranchID})
	if errors.Is(err, ErrCompactionUnsupported) || errors.Is(err, ErrCompactionWhileBusy) || errors.Is(err, ErrCompactionTargetChanged) || errors.Is(err, ErrApprovalUnconfirmed) {
		return "", ports.ErrChatCapabilityUnavailable
	}
	return "", err
}
