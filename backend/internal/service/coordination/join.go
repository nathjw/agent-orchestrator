package coordination

import (
	"context"
	"fmt"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

// JoinInput declares a bounded fan-in and one synthesis turn. It is not an
// inferred assignment outcome or a subscription to every future lead turn.
type JoinInput struct {
	RequestID          string           `json:"requestId"`
	LeadSessionID      domain.SessionID `json:"leadSessionId"`
	ReportTo           domain.SessionID `json:"reportTo,omitempty"`
	NotificationPolicy string           `json:"notificationPolicy" enum:"on-completion"`
	Requests           []string         `json:"requests" minItems:"1" maxItems:"16"`
	Message            string           `json:"message" maxLength:"4096"`
}

// Join reserves an explicit fan-in and resolves its original result recipient.
func (s *Service) Join(ctx context.Context, in JoinInput) (domain.CoordinationWork, error) {
	lead, found, err := s.d.Store.GetSession(ctx, in.LeadSessionID)
	if err != nil {
		return domain.CoordinationWork{}, err
	}
	if !found {
		return domain.CoordinationWork{}, apierr.NotFound("SESSION_NOT_FOUND", "Unknown join lead")
	}
	if in.ReportTo == "" {
		id, found := domain.CoordinationWorkID(lead.ClientRequestID)
		if found {
			parent, ok, readErr := s.d.Store.GetCoordinationWork(ctx, id)
			if readErr != nil {
				return domain.CoordinationWork{}, readErr
			}
			if ok && parent.TargetSessionID == lead.ID {
				in.ReportTo = parent.CallerSessionID
			}
		}
	}
	if in.ReportTo == "" || len(in.Requests) == 0 {
		return domain.CoordinationWork{}, apierr.Invalid("JOIN_RECIPIENT_REQUIRED", "Supply child request IDs and --report-to when this lead has no tracked caller", nil)
	}
	return s.Submit(ctx, Input{RequestID: in.RequestID, CallerSessionID: in.ReportTo, NotificationPolicy: in.NotificationPolicy,
		Operation: "send", TargetSessionID: lead.ID, Message: in.Message, AfterRequests: in.Requests})
}

func (s *Service) prepareJoin(ctx context.Context, w domain.CoordinationWork, input *Input) (bool, error) {
	lead, found, err := s.d.Store.GetSession(ctx, w.TargetSessionID)
	if err != nil {
		return false, err
	}
	blocked, err := s.executionBlocked(ctx, lead)
	if err != nil {
		return false, err
	}
	if !found || blocked {
		return false, s.finish(ctx, w, "cancelled", "", "The summary lead stopped or became read-only before its join dispatched")
	}
	if domain.NormalizeSessionMode(lead.Mode) != domain.SessionModeChat {
		return false, s.finish(ctx, w, "cancelled", "", "The summary lead changed interface; joined synthesis requires Chat")
	}
	if w.DispatchMessage != "" {
		input.Message = w.DispatchMessage
		return true, nil
	}
	var members []domain.CoordinationWork
	for _, id := range input.AfterRequests {
		member, found, err := s.d.Store.GetCoordinationWork(ctx, id)
		if err != nil {
			return false, err
		}
		if !found || member.Phase != "finished" {
			return false, nil
		}
		if member.CallerSessionID != lead.ID {
			return false, s.finish(ctx, w, "failed", "", "A declared child request belongs to a different lead")
		}
		members = append(members, member)
	}
	var message strings.Builder
	fmt.Fprintf(&message, "[AO joined assignment %s]\nAll %d selected child requests have ended. Their outcomes are listed below; failed/interrupted children are not successes.\n", w.ID, len(members))
	for _, member := range members {
		fmt.Fprintf(&message, "\nRequest %s; session %s; outcome %s. Read its exact result: ao work result %s\n", member.ID, member.TargetSessionID, member.Outcome, member.ID)
		if member.ErrorMessage != "" {
			fmt.Fprintf(&message, "Details: %s\n", member.ErrorMessage)
		}
		if s.d.Artifacts != nil {
			artifacts, err := s.d.Artifacts(ctx, member.TargetSessionID)
			if err != nil {
				return false, err
			}
			for _, artifact := range artifacts {
				if len(artifact.Href) <= 1024 {
					fmt.Fprintf(&message, "Artifact: [%s](%s)\n", domain.BoundCoordinationText(artifact.Path, 200), artifact.Href)
					break
				}
			}
		}
	}
	fmt.Fprintf(&message, "\nRequested synthesis:\n%s\n\nReturn the final synthesis in this turn's final response and register any deliverables. The daemon automatically sends this exact turn's result and artifact references to %s. Do not send a completion ping or run ao report --done for this joined assignment. Do not poll child status or refine approximate length to an exact word count.\n", input.Message, w.CallerSessionID)
	input.Message, err = s.d.Store.SetCoordinationJoinMessage(ctx, w.ID, message.String())
	return err == nil, err
}
