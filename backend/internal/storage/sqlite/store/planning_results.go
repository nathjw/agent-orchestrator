package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

func planningResults(ctx context.Context, q *gen.Queries, task gen.TaskWorkflow) ([]domain.PlanningResult, bool, error) {
	rows, err := q.ListPlanningResults(ctx, task.TaskID)
	if err != nil {
		return nil, false, err
	}
	results := make([]domain.PlanningResult, 0, len(rows))
	ready := false
	for _, row := range rows {
		result := domain.PlanningResult{PresentationOnly: row.PresentationOnly, TurnID: row.TurnID, ID: row.ID, TaskID: domain.SessionID(row.TaskID), Epoch: row.Epoch, Summary: row.Summary, DeliveredAt: row.DeliveredAt, Current: !task.DeliveryAfter.Valid || row.DeliveredAt.After(task.DeliveryAfter.Time)}
		if err := json.Unmarshal([]byte(row.ReferencesJson), &result.References); err != nil {
			return nil, false, err
		}
		ready = ready || (result.Current && !result.PresentationOnly)
		results = append(results, result)
	}
	return results, ready, nil
}

// DeliverPlanningResult records an explicit declaration, never inferring delivery
// from artifacts or turn status. References and lifecycle are checked atomically.
func (s *Store) DeliverPlanningResult(ctx context.Context, id domain.SessionID, input domain.PlanningDelivery) (domain.TaskWorkflow, error) {
	if err := input.Validate(); err != nil {
		return domain.TaskWorkflow{}, err
	}
	payload, _ := json.Marshal(input)
	digest := sha256.Sum256(payload)
	hash := hex.EncodeToString(digest[:])
	_, err := taskWrite(ctx, s, id, func(ctx context.Context, q *gen.Queries) (struct{}, error) {
		fail := func(err error) (struct{}, error) { return struct{}{}, err }
		task, err := q.GetTaskWorkflow(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return fail(ports.ErrSessionNotFound)
		}
		if err != nil {
			return fail(err)
		}
		rec, err := q.GetSession(ctx, id)
		if err != nil {
			return fail(err)
		}
		if rec.TaskType != string(domain.TaskPlanning) || task.TaskID != string(id) {
			return fail(domain.ErrTaskTypeIneligible)
		}
		old, err := q.GetPlanningResultByRequest(ctx, gen.GetPlanningResultByRequestParams{TaskID: task.TaskID, RequestID: input.RequestID})
		if err == nil {
			if old.RequestHash != hash {
				return fail(domain.ErrTaskRequestConflict)
			}
			return struct{}{}, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fail(err)
		}
		if task.Revision != input.ExpectedRevision {
			return fail(domain.ErrTaskChanged)
		}
		if err := requireTaskExecution(ctx, q, id); err != nil {
			return fail(err)
		}
		if rec.IsTerminated {
			return fail(domain.ErrTaskExecutionClosed)
		}
		held, err := q.PlanningDeliveryHeld(ctx, id)
		if err != nil {
			return fail(err)
		}
		if !held.Valid || held.Bool {
			return fail(domain.ErrTaskUnsettled)
		}
		refs, err := validateResultReferences(ctx, q, id, input.References)
		if err != nil {
			return fail(err)
		}
		encoded, _ := json.Marshal(refs)
		_, err = q.InsertPlanningResult(ctx, gen.InsertPlanningResultParams{ID: uuid.NewString(), TaskID: task.TaskID, RequestID: input.RequestID, RequestHash: hash, Epoch: task.Epoch, Summary: input.Summary, ReferencesJson: string(encoded), DeliveredAt: time.Now().UTC()})
		return struct{}{}, err
	})
	if err != nil {
		return domain.TaskWorkflow{}, err
	}
	result, found, err := s.GetTaskWorkflow(ctx, id)
	if err == nil && !found {
		return result, ports.ErrSessionNotFound
	}
	return result, err
}

func validatePlanningCompletion(ctx context.Context, q *gen.Queries, id domain.SessionID, reason string) error {
	// Explicit acceptance is the human's completion decision, even when the
	// agent omitted delivery. Do not invent output-ready evidence or reuse an
	// earlier cycle's results. Automatic PR settlement cannot accept planning.
	if reason != "accepted" {
		return domain.ErrTaskDeliveryUnaccepted
	}
	held, err := q.PlanningDeliveryHeld(ctx, id)
	if err != nil {
		return err
	}
	if !held.Valid || held.Bool {
		return domain.ErrTaskUnsettled
	}
	budget, err := q.GetTaskCostLimit(ctx, id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && budget.Reached {
		return domain.ErrTaskCostLimitReached
	}
	return nil
}

// Shared validation for delivery and explicit presentation; neither trusts supplied attribution.
func validateResultReferences(ctx context.Context, q *gen.Queries, id domain.SessionID, input []domain.PlanningReference) ([]domain.PlanningReference, error) {
	refs := make([]domain.PlanningReference, 0, len(input))
	for _, ref := range input {
		var err error
		validated := ref
		switch ref.Kind {
		case "artifact":
			session := ref.SessionID
			if session == "" {
				session = id
			}
			a, e := q.PlanningArtifactReference(ctx, gen.PlanningArtifactReferenceParams{TaskID: id, SessionID: session, Path: ref.Reference, ArtifactID: ref.ArtifactID})
			err = e
			if (ref.ArtifactID != "" && ref.ArtifactID != a.ID) || (ref.ProjectID != "" && (a.ProjectID == nil || ref.ProjectID != *a.ProjectID)) {
				return nil, domain.ErrPlanningResultInvalid
			}
			validated.SessionID, validated.ArtifactID = a.SessionID, a.ID
			validated.Reference = a.Path
			if err == nil && ref.Version > 0 {
				versions, e := q.ListSessionArtifactVersions(ctx, gen.ListSessionArtifactVersionsParams{SessionID: a.SessionID, Path: a.Path})
				if e != nil {
					return nil, e
				}
				found := false
				for _, v := range versions {
					if v.Version == ref.Version && (ref.Fingerprint == "" || ref.Fingerprint == v.Sha256) {
						found = true
						validated.Fingerprint = v.Sha256
					}
				}
				if !found {
					return nil, domain.ErrPlanningResultInvalid
				}
			}
			if a.ProjectID != nil {
				validated.ProjectID = *a.ProjectID
			}
		case "response":
			m, e := q.PlanningResponseReference(ctx, gen.PlanningResponseReferenceParams{TaskID: id, MessageID: ref.Reference})
			err = e
			validated.SessionID, validated.ConversationID, validated.TurnID = m.SessionID, m.ConversationID, m.TurnID
			if m.ProjectID != nil {
				validated.ProjectID = *m.ProjectID
			}
		case "proposal":
			w, e := q.PlanningProposalReference(ctx, gen.PlanningProposalReferenceParams{TaskID: id, ItemID: ref.Reference})
			err = e
			validated.SessionID, validated.ProjectID = domain.SessionID(w.RaisedBySessionID), domain.ProjectID(w.ProjectID)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrPlanningResultInvalid
		}
		if err != nil {
			return nil, err
		}

		if ref.SessionID != "" && ref.SessionID != validated.SessionID || ref.ProjectID != "" && ref.ProjectID != validated.ProjectID {
			return nil, domain.ErrPlanningResultInvalid
		}
		validated.Supporting, err = validateResultReferences(ctx, q, id, ref.Supporting)
		if err != nil {
			return nil, err
		}
		refs = append(refs, validated)
	}
	return refs, nil
}
