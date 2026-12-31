package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/pressly/goose/v3"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/gitworktree"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/scratch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func init() {
	goose.AddMigrationContext(finishInvocationPurge, nil)
}

// The scheduled_agent migration has already severed launch authority. Consume
// its removal receipts once, before dropping the staging table. Never consult
// current session queries here: future schemas may have different columns.
func finishInvocationPurge(ctx context.Context, tx *sql.Tx) error {
	var dbPath string
	if err := tx.QueryRowContext(ctx, "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&dbPath); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT i.session_id,i.run_id,i.project_id,i.session_created_at,
	i.session_generation,i.workspace_path,i.repository_pins,coalesce(f.workspace_disposition='removed',0)
	FROM invocation_cleanup i JOIN sessions s ON s.id=i.session_id
	LEFT JOIN session_cleanup_facts f ON f.session_id=s.id AND f.session_generation=i.session_generation
	WHERE s.is_terminated AND s.automation_invocation AND s.automation_run_id IS NULL
	AND s.runtime_handle_id='' AND s.runtime_launch_id='' AND s.created_at=i.session_created_at
	AND coalesce(s.project_id,'')=i.project_id AND s.cleanup_generation=i.session_generation
	AND s.workspace_path=i.workspace_path`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var rec domain.SessionRecord
		var run domain.AutomationRunID
		var pins string
		var removed bool
		if err := rows.Scan(&rec.ID, &run, &rec.ProjectID, &rec.CreatedAt, &rec.CleanupGeneration, &rec.Metadata.WorkspacePath, &pins, &removed); err != nil {
			return err
		}
		rec.IsTerminated, rec.AutomationInvocation, rec.AutomationRunID = true, true, &run
		disposition, code := "removed", ""
		// Unverified paths must be preserved, without blocking startup or
		// authorizing a later periodic sweep to try deleting them again.
		if err := purgeReservation(ctx, filepath.Dir(dbPath), rec, pins, removed); err != nil {
			disposition, code = "failed", "WORKSPACE_CLEANUP_FAILED"
		}
		if removed {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO session_cleanup_facts
			(session_id,session_generation,runtime_released_at,workspace_disposition,failure_code)
			VALUES(?,?,CURRENT_TIMESTAMP,?,?) ON CONFLICT(session_id) DO UPDATE SET
			session_generation=excluded.session_generation,runtime_released_at=excluded.runtime_released_at,
			workspace_disposition=excluded.workspace_disposition,failure_code=excluded.failure_code,next_attempt_at=NULL`,
			rec.ID, rec.CleanupGeneration, disposition, code); err != nil {
			return err
		}
	}
	return rows.Err()
}

func purgeReservation(ctx context.Context, root string, rec domain.SessionRecord, pins string, removed bool) error {
	run := *rec.AutomationRunID
	if !filepath.IsAbs(root) || run == "" || rec.ID == "" {
		return domain.ErrSessionChanged
	}
	path := filepath.Join(root, fmt.Sprintf("automation-recovery-%x.json", sha256.Sum256([]byte(run))))
	info, err := os.Lstat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if info != nil {
		if !info.Mode().IsRegular() {
			return domain.ErrSessionChanged
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var file struct {
			SessionID     domain.SessionID
			RunID         domain.AutomationRunID
			WorkspacePath string
			Turn          *struct {
				ID        domain.AutomationRunID
				SessionID domain.SessionID
			}
		}
		if json.Unmarshal(data, &file) != nil || file.SessionID != rec.ID || file.RunID != run {
			return domain.ErrSessionChanged
		}
		if file.Turn != nil {
			if file.WorkspacePath != "" || file.Turn.ID != run || file.Turn.SessionID != rec.ID {
				return domain.ErrSessionChanged
			}
		} else {
			if rec.ProjectID != "" || file.WorkspacePath == "" || rec.Metadata.WorkspacePath != "" && rec.Metadata.WorkspacePath != file.WorkspacePath {
				return domain.ErrSessionChanged
			}
			rec.Metadata.WorkspacePath = file.WorkspacePath
		}
	}
	if !removed {
		if rec.ProjectID != "" {
			var repos []domain.AutomationRepository
			if pins != "" && json.Unmarshal([]byte(pins), &repos) != nil {
				return domain.ErrSessionChanged
			}
			if err := gitworktree.ReclaimAutomation(ctx, filepath.Join(root, "automation-worktrees"), rec, repos); err != nil {
				return err
			}
		} else if rec.Metadata.WorkspacePath != "" {
			base := filepath.Join(root, "automation-workers")
			if dir, err := os.Lstat(base); err != nil || !dir.IsDir() {
				return domain.ErrSessionChanged
			}
			ws, err := scratch.New(scratch.Options{ManagedRoot: base})
			if err != nil {
				return err
			}
			if err := ws.DestroyInvocation(ctx, ports.WorkspaceInfo{SessionID: rec.ID, Path: rec.Metadata.WorkspacePath}); err != nil {
				return err
			}
		}
	}
	if info != nil {
		return os.Remove(path)
	}
	return nil
}
