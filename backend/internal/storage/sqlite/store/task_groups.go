package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/google/uuid"
)

func taskGroup(row gen.TaskGroup) domain.TaskGroup {
	return domain.TaskGroup{ID: row.ID, ProjectID: domain.ProjectID(row.ProjectID), Name: row.Name, Revision: row.Revision}
}

func (s *Store) ListTaskGroups(ctx context.Context, p domain.ProjectID) ([]domain.TaskGroup, error) {
	if _, err := s.qr.GetProject(ctx, p); err != nil {
		return nil, err
	}
	rows, err := s.qr.ListTaskGroups(ctx, string(p))
	if err != nil {
		return nil, err
	}
	out := make([]domain.TaskGroup, len(rows))
	for i, row := range rows {
		out[i] = taskGroup(row)
	}
	return out, nil
}

func (s *Store) groupWrite(ctx context.Context, fn func(*gen.Queries) error) error {
	if err := s.writeMu.LockContext(ctx); err != nil {
		return err
	}
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "edit task groups", fn)
}

func (s *Store) CreateTaskGroup(ctx context.Context, p domain.ProjectID, input, requestID string) (domain.TaskGroup, error) {
	name, key, err := domain.TaskGroupName(input)
	if err != nil {
		return domain.TaskGroup{}, err
	}
	if strings.TrimSpace(requestID) == "" || len(requestID) > 128 {
		return domain.TaskGroup{}, domain.ErrTaskGroupConflict
	}
	var row gen.TaskGroup
	err = s.groupWrite(ctx, func(q *gen.Queries) error {
		if _, err := q.GetProject(ctx, p); err != nil {
			return err
		}
		old, err := q.TaskGroupRequest(ctx, gen.TaskGroupRequestParams{ProjectID: string(p), RequestID: requestID})
		if err == nil {
			if old.Retired || old.OriginalName != name {
				return domain.ErrTaskGroupConflict
			}
			row = old
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		row, err = q.CreateTaskGroup(ctx, gen.CreateTaskGroupParams{ID: uuid.NewString(), ProjectID: string(p), Name: name, NameKey: key, OriginalName: name, RequestID: requestID})
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrTaskGroupName
		}
		return err
	})
	return taskGroup(row), err
}

func (s *Store) RenameTaskGroup(ctx context.Context, p domain.ProjectID, ref domain.TaskGroupRef, input string) (domain.TaskGroup, error) {
	name, key, err := domain.TaskGroupName(input)
	if err != nil {
		return domain.TaskGroup{}, err
	}
	var row gen.TaskGroup
	err = s.groupWrite(ctx, func(q *gen.Queries) error {
		if err := checkGroup(ctx, q, p, ref); err != nil {
			return err
		}
		var err error
		row, err = q.RenameTaskGroup(ctx, gen.RenameTaskGroupParams{ProjectID: string(p), ID: ref.ID, Revision: ref.Revision, Name: name, NameKey: key})
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrTaskGroupName
		}
		return err
	})
	return taskGroup(row), err
}

func (s *Store) DeleteTaskGroup(ctx context.Context, p domain.ProjectID, ref domain.TaskGroupRef) error {
	return s.groupWrite(ctx, func(q *gen.Queries) error {
		if err := checkGroup(ctx, q, p, ref); err != nil {
			return err
		}
		if err := requireGroupOpen(ctx, q, ref.ID); err != nil {
			return err
		}
		n, err := q.RetireTaskGroup(ctx, gen.RetireTaskGroupParams{ProjectID: string(p), ID: ref.ID, Revision: ref.Revision})
		if err == nil && n != 1 {
			return domain.ErrTaskGroupInUse
		}
		return err
	})
}

func checkGroup(ctx context.Context, q *gen.Queries, p domain.ProjectID, ref domain.TaskGroupRef) error {
	row, err := q.GetTaskGroup(ctx, gen.GetTaskGroupParams{ProjectID: string(p), ID: ref.ID})
	if errors.Is(err, sql.ErrNoRows) || err == nil && row.Revision != ref.Revision {
		return domain.ErrTaskGroupConflict
	}
	return err
}

func groupColumn(id string) sql.NullString { return sql.NullString{String: id, Valid: id != ""} }

func (s *Store) SetTaskGroup(ctx context.Context, p domain.ProjectID, id domain.SessionID, revision int64, ref domain.TaskGroupRef) error {
	return s.groupWrite(ctx, func(q *gen.Queries) error {
		if ref != (domain.TaskGroupRef{}) {
			if err := checkGroup(ctx, q, p, ref); err != nil {
				return err
			}
		}
		if err := writeMembership(ctx, q, p, id, revision, ref.ID, ""); err != nil {
			return err
		}
		return observeOwnerGroup(ctx, q, "session", string(id))
	})
}

func writeMembership(ctx context.Context, q *gen.Queries, p domain.ProjectID, id domain.SessionID, revision int64, group string, joinedBy domain.SessionID) error {
	r, err := q.GetSession(ctx, id)
	// An included source can disappear while the related draft is open.
	// Refuse promotion without consuming its prepared workspace.
	if joinedBy != "" && errors.Is(err, sql.ErrNoRows) {
		return domain.ErrTaskGroupConflict
	}
	if err != nil {
		return err
	}
	if p == "" || projectIDValue(r.ProjectID) != p || r.Kind != domain.KindWorker || r.TaskParentID.Valid || r.IsTaskPreparation || r.TaskGroupRevision != revision || joinedBy != "" && r.TaskGroupID != "" {
		return domain.ErrTaskGroupConflict
	}
	if group != r.TaskGroupID {
		if err := protectGroupHistory(ctx, q, id); err != nil {
			return err
		}
		if err := requireGroupOpen(ctx, q, group); err != nil {
			return err
		}
	}
	return q.SaveTaskMembership(ctx, gen.SaveTaskMembershipParams{TaskID: string(id), GroupID: groupColumn(group), JoinedBySeed: groupColumn(string(joinedBy))})
}

func initialTaskGroup(ctx context.Context, q *gen.Queries, id domain.SessionID, rec domain.SessionRecord) error {
	launch := rec.InitialTaskGroup
	if launch == nil {
		return nil
	}
	if launch.SavedAssignment {
		// A validated queue assignment pins its identity across renames.
		_, err := q.GetTaskGroup(ctx, gen.GetTaskGroupParams{ProjectID: string(rec.ProjectID), ID: launch.Group.ID})
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrTaskGroupConflict
		}
		if err != nil {
			return err
		}
	} else if err := checkGroup(ctx, q, rec.ProjectID, launch.Group); err != nil {
		return err
	}
	if launch.IncludeTaskID != "" {
		if err := writeMembership(ctx, q, rec.ProjectID, launch.IncludeTaskID, launch.IncludeTaskRevision, launch.Group.ID, id); err != nil {
			return err
		}
	}
	if err := writeMembership(ctx, q, rec.ProjectID, id, 0, launch.Group.ID, ""); err != nil {
		return err
	}
	if err := observeOwnerGroup(ctx, q, "session", string(id)); err != nil {
		return err
	}
	// A related source may itself use up the entire remaining budget. Roll
	// the launch back together with its tentative source membership.
	return requireGroupOpen(ctx, q, launch.Group.ID)
}

func queueGroup(ctx context.Context, q *gen.Queries, p domain.ProjectID, old sql.NullString, change *domain.TaskGroupRef) (sql.NullString, error) {
	if change == nil {
		return old, nil
	}
	if old.Valid && old.String != change.ID {
		if err := requireGroupOpen(ctx, q, old.String); err != nil {
			return old, err
		}
	}
	if *change == (domain.TaskGroupRef{}) {
		return sql.NullString{}, nil
	}
	return groupColumn(change.ID), checkGroup(ctx, q, p, *change)
}
