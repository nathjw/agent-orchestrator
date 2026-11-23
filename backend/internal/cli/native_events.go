package cli

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/datadirlock"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/nativeevents"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func (c *commandContext) postNativeActivity(ctx context.Context, sessionID, path string, req setActivityAPIRequest, payload []byte) error {
	var metadata struct {
		Protocol int `json:"ao_coordination_protocol"`
	}
	_ = json.Unmarshal(normalizeHookPayload(payload), &metadata)
	if metadata.Protocol != 1 || !nativeevents.Supports(domain.AgentHarness(req.Harness)) || req.LaunchID == "" || (req.AgentSessionID == "" && req.Event != "ready") || req.SubagentID != "" {
		return c.postActivityHook(ctx, path, req)
	}
	// Only native turn and launch boundaries participate in guaranteed delivery.
	// Tool activity stays observational and cannot certify a turn's completion.
	switch req.Event {
	case "session-start", "ready", "user-prompt-submit", "stop", "stop-failure", "interrupt":
	default:
		return c.postActivityHook(ctx, path, req)
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	req.CoordinationProtocol = 1
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	sid := domain.SessionID(sessionID)
	if err := nativeevents.Append(cfg.DataDir, nativeevents.Receipt{SessionID: sid, Body: body, Signal: ports.ActivitySignal{
		Timestamp: req.ObservedAt, Valid: req.State != "", State: domain.ActivityState(req.State), Event: req.Event,
		ExpectedHarness: domain.AgentHarness(req.Harness), AgentSessionID: req.AgentSessionID, LaunchID: req.LaunchID,
		LatestUserPrompt: req.LatestUserPrompt, LatestAssistantUpdate: req.LatestAssistantUpdate,
		FinalAssistantMessage: req.FinalAssistantMessage, TurnUserRequest: req.TurnUserRequest,
		ConversationCheckpointOrigin: req.ConversationCheckpointOrigin, CoordinationID: req.CoordinationID,
		CoordinationProtocol: 1, ProviderTurnID: req.ProviderTurnID, TranscriptPath: req.TranscriptPath,
	}}); err != nil {
		return err
	}
	err = nativeevents.Drain(ctx, cfg.DataDir, func(ctx context.Context, receipt nativeevents.Receipt) error {
		var saved setActivityAPIRequest
		if err := json.Unmarshal(receipt.Body, &saved); err != nil {
			return err
		}
		return c.postActivityHook(ctx, "sessions/"+url.PathEscape(string(receipt.SessionID))+"/activity", saved)
	})
	if errors.Is(err, datadirlock.ErrLocked) {
		return nil // The daemon/another hook owns the durable pending receipt.
	}
	return err
}
