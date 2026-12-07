package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// ReserveArtifactOperation binds the request to its original turn before any
// filesystem work. An interrupted retry can never attach to a later turn.
func (s *Store) ReserveArtifactOperation(ctx context.Context, id domain.SessionID, requestID, input string) (string, error) {
	var result string
	err := s.taskWrite(ctx, id, func(ctx context.Context, q *gen.Queries) error {
		if err := q.ReserveArtifactOperation(ctx, gen.ReserveArtifactOperationParams{SessionID: string(id), RequestID: requestID, InputJson: input}); err != nil {
			return err
		}
		row, err := q.GetArtifactOperation(ctx, gen.GetArtifactOperationParams{SessionID: string(id), RequestID: requestID})
		if err != nil {
			return err
		}
		if row.InputJson != input {
			return apierr.Conflict("ARTIFACT_REQUEST_CONFLICT", "Request ID was already used with different arguments", nil)
		}
		result = row.ResultJson
		return nil
	})
	return result, err
}

// CompleteArtifactOperation commits the outcome and all presentation activities
// atomically. SQLite's existing activity triggers publish timeline changes.
func (s *Store) CompleteArtifactOperation(ctx context.Context, id domain.SessionID, result domain.ArtifactPresentResult, now time.Time) (domain.ArtifactPresentResult, error) {
	err := s.taskWrite(ctx, id, func(ctx context.Context, q *gen.Queries) error {
		row, err := q.GetArtifactOperation(ctx, gen.GetArtifactOperationParams{SessionID: string(id), RequestID: result.RequestID})
		if err != nil {
			return err
		}
		if row.ResultJson != "" {
			return json.Unmarshal([]byte(row.ResultJson), &result)
		}
		turn, err := q.ArtifactOperationTurn(ctx, gen.ArtifactOperationTurnParams{TurnID: row.TurnID.String, SessionID: id})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if len(result.Results) > 0 {
			session, e := q.GetSession(ctx, id)
			if e != nil {
				return e
			}
			taskID := id
			if session.TaskParentID.Valid {
				taskID = domain.SessionID(session.TaskParentID.String)
			}
			task, e := q.GetTaskWorkflow(ctx, taskID)
			if e != nil {
				return e
			}
			refs, e := validateResultReferences(ctx, q, taskID, result.Results)
			if e != nil {
				return e
			}
			result.Results = refs
			encoded, e := json.Marshal(refs)
			if e != nil {
				return e
			}
			if e := q.InsertResultPresentation(ctx, gen.InsertResultPresentationParams{ID: uuid.NewString(), TaskID: string(taskID), RequestID: "presentation:" + string(id) + ":" + result.RequestID, RequestHash: row.InputJson, Epoch: task.Epoch, Summary: "Results", ReferencesJson: string(encoded), DeliveredAt: now, TurnID: row.TurnID.String}); e != nil {
				return e
			}
		}
		for i := range result.Artifacts {
			ref := &result.Artifacts[i]
			if len(result.Results) > 0 {
				ref.Presentation, ref.Reason = "panel_only", "result_area"
				continue
			}
			if ref.Presentation != "inline" {
				continue
			}
			if !row.TurnID.Valid || errors.Is(err, sql.ErrNoRows) {
				ref.Presentation, ref.Reason = "panel_only", "no_active_chat_turn"
				result.Partial = true
				continue
			}
			detail, marshalErr := json.Marshal(map[string]any{"event": "artifact", "artifact": map[string]any{
				"path": ref.Path, "name": ref.Title, "url": "/api/v1/sessions/" + url.PathEscape(string(id)) + "/artifact-files/" + (&url.URL{Path: ref.Path}).EscapedPath(),
				"artifactId": ref.ArtifactID, "savedVersion": ref.Version, "fingerprint": ref.Fingerprint, "href": ref.Href,
			}})
			if marshalErr != nil {
				return marshalErr
			}
			seq, seqErr := q.NextConversationSequence(ctx, gen.NextConversationSequenceParams{ID: turn.ConversationID, UpdatedAt: now})
			if seqErr != nil {
				return seqErr
			}
			if insertErr := q.InsertConversationActivity(ctx, gen.InsertConversationActivityParams{
				ID: uuid.NewString(), ConversationID: turn.ConversationID, TurnID: sql.NullString{String: turn.ID, Valid: true}, Sequence: seq,
				Kind: domain.ActivityKindSystem, Status: domain.ActivityStatusCompleted, Summary: ref.Title, DetailJson: string(detail),
				ProviderItemID: "artifact-present:" + result.RequestID + ":" + ref.ArtifactID, CreatedAt: now, UpdatedAt: now,
			}); insertErr != nil {
				return insertErr
			}
		}
		raw, err := json.Marshal(result)
		if err != nil {
			return err
		}
		return q.FinishArtifactOperation(ctx, gen.FinishArtifactOperationParams{SessionID: string(id), RequestID: result.RequestID, ResultJson: string(raw)})
	})
	return result, err
}

// LinkRenderArtifact associates retention with the existing render presentation.
func (s *Store) LinkRenderArtifact(ctx context.Context, id domain.SessionID, renderID string, ref domain.ArtifactReference) error {
	raw, err := json.Marshal(ref)
	if err != nil {
		return err
	}
	q, unlock := s.conversationWriter(ctx)
	defer unlock()
	return q.LinkRenderArtifact(ctx, gen.LinkRenderArtifactParams{SessionID: id, ProviderItemID: "render:" + renderID, Reference: string(raw), UpdatedAt: time.Now().UTC()})
}

// ArtifactOperationResult reads an already committed retention without touching
// the live filename (which may since have been renamed).
func (s *Store) ArtifactOperationResult(ctx context.Context, id domain.SessionID, key string) (string, error) {
	row, err := s.qr.GetArtifactOperation(ctx, gen.GetArtifactOperationParams{SessionID: string(id), RequestID: key})
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return row.ResultJson, err
}

// CommitRenderOperation records an inline render and its retry result together.
// Later calls update only the retention outcome; they never create another event.
func (s *Store) CommitRenderOperation(ctx context.Context, id domain.SessionID, key, result string, activity domain.ConversationActivity, now time.Time) error {
	return s.taskWrite(ctx, id, func(ctx context.Context, q *gen.Queries) error {
		row, err := q.GetArtifactOperation(ctx, gen.GetArtifactOperationParams{SessionID: string(id), RequestID: key})
		if err != nil {
			return err
		}
		if row.ResultJson != "" && activity.ID != "" {
			return nil
		}
		if row.ResultJson != "" {
			var prior struct{ RetentionAttempted bool }
			if err := json.Unmarshal([]byte(row.ResultJson), &prior); err != nil {
				return err
			}
			if prior.RetentionAttempted {
				return nil
			}
		}
		if row.ResultJson == "" {
			turn, err := q.ArtifactOperationTurn(ctx, gen.ArtifactOperationTurnParams{TurnID: row.TurnID.String, SessionID: id})
			if errors.Is(err, sql.ErrNoRows) {
				return apierr.Conflict("RENDER_NO_ACTIVE_TURN", "No active Chat turn", nil)
			}
			if err != nil {
				return err
			}
			seq, err := q.NextConversationSequence(ctx, gen.NextConversationSequenceParams{ID: turn.ConversationID, UpdatedAt: now})
			if err != nil {
				return err
			}
			if err := q.InsertConversationActivity(ctx, gen.InsertConversationActivityParams{ID: activity.ID, ConversationID: turn.ConversationID, TurnID: sql.NullString{String: turn.ID, Valid: true}, Sequence: seq, Kind: domain.ActivityKindSystem, Status: domain.ActivityStatusCompleted, Summary: activity.Summary, DetailJson: string(activity.Detail), ProviderItemID: activity.ProviderItemID, CreatedAt: now, UpdatedAt: now}); err != nil {
				return err
			}
		}
		return q.FinishArtifactOperation(ctx, gen.FinishArtifactOperationParams{SessionID: string(id), RequestID: key, ResultJson: result})
	})
}

// ValidatePresentationReferences checks result ownership without declaring delivery.
func (s *Store) ValidatePresentationReferences(ctx context.Context, id domain.SessionID, refs []domain.PlanningReference) ([]domain.PlanningReference, error) {
	rec, err := s.qr.GetSession(ctx, id)
	if err != nil {
		return nil, err
	}
	if rec.TaskParentID.Valid {
		id = domain.SessionID(rec.TaskParentID.String)
	}
	return validateResultReferences(ctx, s.qr, id, refs)
}
