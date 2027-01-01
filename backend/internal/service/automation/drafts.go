package automation

import (
	"context"
	"fmt"
	"reflect"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

// DraftGrantHostID binds grants to the daemon, independent of client pairing IDs.
func (s *Service) DraftGrantHostID() string {
	return s.hostID
}

func applyDraftGrant(a *domain.Automation, grant *domain.AutomationDraftGrant, revoke bool) error {
	if revoke && grant != nil {
		return apierr.Invalid("INVALID_DRAFT_GRANT", "Choose either a draft grant or revocation", nil)
	}
	if revoke {
		a.DraftGrant = nil
	} else if grant != nil && !reflect.DeepEqual(a.DraftGrant, grant) {
		a.DraftGrant = grant
	}
	return nil
}

// A saved approval covers only the reviewed configuration. Compare after
// resolving the schedule in both preview and save, before updating timestamps.
func clearUnrenewedPending(rec *domain.Automation, original domain.Automation, supplied *domain.AutomationDraftGrant) {
	if supplied != nil || rec.DraftGrant == nil || !rec.DraftGrant.MarkPending || *rec == original {
		return
	}
	grant := *rec.DraftGrant
	grant.MarkPending = false
	rec.DraftGrant = &grant
}

func (s *Service) validateDraftGrant(ctx context.Context, a domain.Automation) error {
	g := a.DraftGrant
	if g == nil {
		return nil
	}
	invalid := apierr.Invalid("INVALID_DRAFT_GRANT", "Choose this host, an active destination and lane, a reviewed Planning lead, a future expiry and a limit from 1 to 10", nil)
	store, ok := s.store.(interface {
		ListWorkQueueLanes(context.Context, domain.ProjectID) ([]domain.WorkQueueLane, error)
	})
	if !ok || !g.Allows(s.hostID, a.Target, a.ProjectID, s.clock()) || !g.ProjectID.Valid() || !domain.ValidCoordinationRequestID(g.LaneID) || g.Settings().Validate() != nil || g.Lead.AgentConfig.UseMemories != nil {
		return invalid
	}
	project, found, err := s.store.GetProject(ctx, string(g.ProjectID))
	if err != nil || !found || !project.ArchivedAt.IsZero() {
		return invalid
	}
	lanes, err := store.ListWorkQueueLanes(ctx, g.ProjectID)
	if err != nil {
		return err
	}
	for _, lane := range lanes {
		if lane.ID == g.LaneID && lane.ProjectID == g.ProjectID {
			return nil
		}
	}
	return invalid
}

func draftInstructions(g *domain.AutomationDraftGrant) string {
	if g == nil {
		return ""
	}
	instructions := fmt.Sprintf("\nYou may propose Planning drafts with ao work-queue raise --project %s --lane %s --request-id STABLE_ID --title TITLE --description BRIEF. Use a stable ID per proposal across retries. No attachments, dependencies or workflow selection. Limit %d including retries, expires %s. Return the receipt IDs and links. This destination gives no additional project or memory access.", g.ProjectID, g.LaneID, g.MaxDrafts, g.ExpiresAt.UTC().Format(time.RFC3339))
	if g.MarkPending {
		return instructions + fmt.Sprintf(" This run may mark its own unchanged drafts pending with ao work-queue mark-pending ITEM_ID --project %s --revision ITEM_REVISION using the creation receipt. A running queue may pick them up immediately. Never retry with a newer revision.", g.ProjectID)
	}
	return instructions + " Leave drafts for human review."
}
