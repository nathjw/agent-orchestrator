package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const forkBaselineVersion int64 = 20261128105510560

// The last deployed schema before cooperative pauses is also supported. The
// rebuild creates that new, empty table directly from the canonical baseline.
const forkMinimumSourceVersion int64 = 20261127181715449
const forkWorkers = "'', 'claude-code', 'codex', 'opencode', 'opencode-v2', 'grok', 'qwen', 'gemini', 'copilot', 'kimi', 'deepseek-harness', 'docker-agent'"
const forkReviewers = "'', 'claude-code', 'codex', 'opencode', 'opencode-v2', 'grok', 'copilot', 'kimi'"

func quoteSQLiteIdent(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

type forkTable struct {
	name         string
	withoutRowID bool
}
type forkObject struct{ kind, name, ddl string }

// rebuildForkBaseline is the sole pre-fork upgrade boundary. It neither replays
// historical migrations nor repairs their receipts. All changes, including the
// new receipt and discarded data, roll back together on failure.
func rebuildForkBaseline(db *sql.DB) (result error) {
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, conn.Close()) }()
	if _, err = conn.ExecContext(ctx, `PRAGMA foreign_keys=OFF`); err != nil {
		return err
	}
	defer func() { _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys=ON`); result = errors.Join(result, err) }()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			result = errors.Join(result, err)
		}
	}()
	if err := forkCheckForeignKeys(tx); err != nil {
		return fmt.Errorf("source database: %w", err)
	}
	counters := map[string]int64{}
	seqRows, err := tx.Query(`SELECT name,seq FROM sqlite_sequence`)
	if err != nil {
		return err
	}
	for seqRows.Next() {
		var name string
		var seq int64
		if err := seqRows.Scan(&name, &seq); err != nil {
			return errors.Join(err, seqRows.Close()) //nolint:sqlclosecheck // Close before returning this scan error; preserve both errors.
		}
		if name != "goose_db_version" {
			counters[name] = seq
		}
	}
	if err := seqRows.Err(); err != nil {
		return errors.Join(err, seqRows.Close())
	}
	if err := seqRows.Close(); err != nil {
		return err
	}
	rows, err := tx.Query(`SELECT type,name,sql FROM sqlite_schema WHERE sql IS NOT NULL AND name NOT LIKE 'sqlite_%' ORDER BY type,name`)
	if err != nil {
		return err
	}
	var objects []forkObject
	for rows.Next() {
		var o forkObject
		if err := rows.Scan(&o.kind, &o.name, &o.ddl); err != nil {
			return errors.Join(err, rows.Close()) //nolint:sqlclosecheck // Close before returning this scan error; preserve both errors.
		}
		objects = append(objects, o)
	}
	if err := rows.Err(); err != nil {
		return errors.Join(err, rows.Close())
	}
	if err := rows.Close(); err != nil {
		return err
	}
	shadow := map[string]bool{}
	rows, err = tx.Query(`SELECT name FROM pragma_table_list WHERE schema='main' AND type='shadow'`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return errors.Join(err, rows.Close()) //nolint:sqlclosecheck // Close before returning this scan error; preserve both errors.
		}
		shadow[name] = true
	}
	if err := rows.Err(); err != nil {
		return errors.Join(err, rows.Close())
	}
	if err := rows.Close(); err != nil {
		return err
	}
	var tables []forkTable
	for _, o := range objects {
		if o.kind != "table" || shadow[o.name] || strings.Contains(strings.ToUpper(o.ddl), "CREATE VIRTUAL TABLE") || o.name == "goose_db_version" {
			continue
		}
		table := forkTable{o.name, strings.Contains(strings.ToUpper(o.ddl), "WITHOUT ROWID")}
		tables = append(tables, table)
		rowID := "rowid AS __fork_rowid, "
		if table.withoutRowID {
			rowID = ""
		}
		if _, err := tx.Exec(`CREATE TEMP TABLE ` + quoteSQLiteIdent("fork_"+o.name) + ` AS SELECT ` + rowID + `* FROM main.` + quoteSQLiteIdent(o.name)); err != nil {
			return fmt.Errorf("snapshot %s: %w", o.name, err)
		}
	}
	// Drop triggers before deleting tables so no old CDC or other callbacks run.
	for _, kind := range []string{"trigger", "view", "table"} {
		for _, o := range objects {
			if o.kind == kind && !shadow[o.name] {
				if _, err := tx.Exec(`DROP ` + strings.ToUpper(kind) + ` IF EXISTS main.` + quoteSQLiteIdent(o.name)); err != nil {
					return err
				}
			}
		}
	}
	baseline, err := migrationsFS.ReadFile("migrations/20261128105510560_fork_baseline.sql")
	if err != nil {
		return err
	}
	if _, err := tx.Exec(string(baseline)); err != nil {
		return fmt.Errorf("create canonical schema: %w", err)
	}
	rows, err = tx.Query(`SELECT name,sql FROM sqlite_schema WHERE type='trigger'`)
	if err != nil {
		return err
	}
	var triggers []forkObject
	for rows.Next() {
		var o forkObject
		if err := rows.Scan(&o.name, &o.ddl); err != nil {
			return errors.Join(err, rows.Close()) //nolint:sqlclosecheck // Close before returning this scan error; preserve both errors.
		}
		triggers = append(triggers, o)
	}
	if err := rows.Err(); err != nil {
		return errors.Join(err, rows.Close())
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, o := range triggers {
		if _, err := tx.Exec(`DROP TRIGGER ` + quoteSQLiteIdent(o.name)); err != nil {
			return err
		}
	}
	for _, table := range tables {
		var exists int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_schema WHERE type='table' AND name=?`, table.name).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			continue
		}
		columns, err := forkColumns(tx, table.name, "main")
		if err != nil {
			return err
		}
		oldColumns, err := forkColumns(tx, "fork_"+table.name, "temp")
		if err != nil {
			return err
		}
		present := map[string]bool{}
		for _, c := range oldColumns {
			present[c] = true
		}
		var names, values, conditions []string
		if !table.withoutRowID {
			names = append(names, "rowid")
			values = append(values, "__fork_rowid")
		}
		for _, c := range columns {
			if !present[c] {
				continue
			}
			name := quoteSQLiteIdent(c)
			names = append(names, name)
			value := name
			switch c {
			case "harness", "from_harness", "target_harness":
				allowed := forkWorkers
				if table.name == "review" || table.name == "review_run" {
					allowed = forkReviewers
				}
				conditions = append(conditions, name+` IN (`+allowed+`)`)
			case "reviewer_harness":
				value = `CASE WHEN ` + name + ` IN (` + forkReviewers + `) THEN ` + name + ` ELSE '' END`
			case "reviewer_agent_config":
				if present["reviewer_harness"] {
					value = `CASE WHEN reviewer_harness IN (` + forkReviewers + `) THEN ` + name + ` ELSE '' END`
				}
			}
			values = append(values, value)
		}
		if table.name == "agent_install_jobs" {
			conditions = append(conditions, `target <> '' AND target IN (`+forkWorkers+`, 'tmux', 'gh', 'claude')`)
		}
		if table.name == "agent_model_catalog" {
			conditions = append(conditions, `agent_id <> '' AND agent_id IN (`+forkWorkers+`) AND project_id=''`)
		}
		where := ""
		if len(conditions) > 0 {
			where = " WHERE " + strings.Join(conditions, " AND ")
		}
		// Only the two singleton seed tables need replacement of initial rows.
		if table.name == "app_settings" || table.name == "awake_state" {
			if _, err := tx.Exec(`DELETE FROM ` + quoteSQLiteIdent(table.name) + ` WHERE EXISTS (SELECT 1 FROM temp.` + quoteSQLiteIdent("fork_"+table.name) + `)`); err != nil { //nolint:gosec // SQL identifiers are quoted; row values use bound parameters or fixed predicates.
				return err
			}
		}
		if _, err := tx.Exec(`INSERT INTO main.` + quoteSQLiteIdent(table.name) + ` (` + strings.Join(names, ",") + `) SELECT ` + strings.Join(values, ",") + ` FROM temp.` + quoteSQLiteIdent("fork_"+table.name) + where); err != nil { //nolint:gosec // SQL identifiers are quoted; row values use bound parameters or fixed predicates.
			return fmt.Errorf("copy %s: %w", table.name, err)
		}
	}
	if err := forkPurgeConfiguration(tx); err != nil {
		return err
	}
	if err := forkPruneForeignKeys(tx); err != nil {
		return err
	}
	if err := forkPurgeSessionReferences(tx); err != nil {
		return err
	}
	if err := forkPruneForeignKeys(tx); err != nil {
		return err
	}
	if err := forkCheckForeignKeys(tx); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM session_search_owner; DELETE FROM session_search_deleted;`); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO conversation_messages_fts(conversation_messages_fts) VALUES ('rebuild')`); err != nil {
		return err
	}
	for name, seq := range counters {
		var exists int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM sqlite_schema WHERE type='table' AND name=?`, name).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			continue
		}
		result, err := tx.Exec(`UPDATE sqlite_sequence SET seq=MAX(seq,?) WHERE name=?`, seq, name)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			if _, err := tx.Exec(`INSERT INTO sqlite_sequence(name,seq) VALUES(?,?)`, name, seq); err != nil {
				return err
			}
		}
	}
	for _, o := range triggers {
		if _, err := tx.Exec(o.ddl); err != nil {
			return err
		}
	}
	for _, table := range tables {
		if _, err := tx.Exec(`DROP TABLE temp.` + quoteSQLiteIdent("fork_"+table.name)); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`CREATE TABLE goose_db_version (id INTEGER PRIMARY KEY AUTOINCREMENT, version_id BIGINT NOT NULL, is_applied BOOLEAN NOT NULL, tstamp TIMESTAMP DEFAULT CURRENT_TIMESTAMP);
 INSERT INTO goose_db_version(version_id,is_applied) VALUES(0,1),(20261128105510560,1);`); err != nil {
		return err
	}
	var integrity string
	if err := tx.QueryRow(`PRAGMA quick_check`).Scan(&integrity); err != nil {
		return err
	}
	if integrity != "ok" {
		return fmt.Errorf("rebuilt database integrity: %s", integrity)
	}
	return tx.Commit()
}

func forkColumns(tx *sql.Tx, table, schema string) (columns []string, result error) {
	rows, err := tx.Query(`SELECT name FROM pragma_table_info(?,?) ORDER BY cid`, table, schema)
	if err != nil {
		return nil, err
	}
	defer func() { result = errors.Join(result, rows.Close()) }()
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		columns = append(columns, c)
	}
	return columns, rows.Err()
}

func forkCheckForeignKeys(tx *sql.Tx) (result error) {
	rows, err := tx.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, rows.Close()) }()
	if rows.Next() {
		var table, parent string
		var row any
		var id int
		if err := rows.Scan(&table, &row, &parent, &id); err != nil {
			return err
		}
		return fmt.Errorf("foreign key violation: %s row %v references %s", table, row, parent)
	}
	return rows.Err()
}

// Copy filtering can remove FK parents. Apply each relationship's deletion
// semantics, allowing supported task agents to survive a removed parent task.
func forkPruneForeignKeys(tx *sql.Tx) error {
	for {
		rows, err := tx.Query(`PRAGMA foreign_key_check`)
		if err != nil {
			return err
		}
		type violation struct {
			table string
			row   int64
			id    int
		}
		var violations []violation
		for rows.Next() {
			var v violation
			var parent string
			if err := rows.Scan(&v.table, &v.row, &parent, &v.id); err != nil {
				return errors.Join(err, rows.Close()) //nolint:sqlclosecheck // Close before returning this scan error; preserve both errors.
			}
			violations = append(violations, v)
		}
		if err := rows.Err(); err != nil {
			return errors.Join(err, rows.Close())
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if len(violations) == 0 {
			return nil
		}
		var changed int64
		for _, v := range violations {
			rs, err := tx.Query(`SELECT "from",on_delete FROM pragma_foreign_key_list(?) WHERE id=?`, v.table, v.id)
			if err != nil {
				return err
			}
			var cols []string
			var action string
			for rs.Next() {
				var col string
				if err := rs.Scan(&col, &action); err != nil {
					return errors.Join(err, rs.Close()) //nolint:sqlclosecheck // Close before returning this scan error; preserve both errors.
				}
				cols = append(cols, col)
			}
			if err := rs.Err(); err != nil {
				return errors.Join(err, rs.Close())
			}
			if err := rs.Close(); err != nil {
				return err
			}
			query := `DELETE FROM ` + quoteSQLiteIdent(v.table) + ` WHERE rowid=?` //nolint:gosec // SQL identifiers are quoted; row values use bound parameters or fixed predicates.
			canNull := action == "SET NULL" || v.table == "sessions" && len(cols) == 1 && cols[0] == "task_parent_id"
			if action == "RESTRICT" {
				canNull = len(cols) > 0
				for _, col := range cols {
					var required int
					if err := tx.QueryRow(`SELECT "notnull" FROM pragma_table_info(?) WHERE name=?`, v.table, col).Scan(&required); err != nil {
						return err
					}
					if required != 0 {
						canNull = false
					}
				}
			}
			if canNull {
				var assignments []string
				for _, col := range cols {
					assignments = append(assignments, quoteSQLiteIdent(col)+`=NULL`)
				}
				query = `UPDATE ` + quoteSQLiteIdent(v.table) + ` SET ` + strings.Join(assignments, ",") + ` WHERE rowid=?`
			}
			result, err := tx.Exec(query, v.row)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			changed += n
		}
		if changed == 0 {
			return fmt.Errorf("cannot resolve references removed by harness purge")
		}
	}
}

func forkPurgeSessionReferences(tx *sql.Tx) error {
	retired := `SELECT id FROM temp.fork_sessions WHERE id NOT IN (SELECT id FROM sessions)`
	for table, cols := range map[string][]string{
		"conversation_edit_deliveries": {"handled_by_session_id"},
		"cooperative_pauses":           {"caller_session_id", "target_session_id"},
		"coordination_work_requests":   {"caller_session_id", "target_session_id"},
		"coordination_join_members":    {"lead_session_id"},
		"session_forks":                {"fork_session_id", "source_session_id", "root_session_id"},
		"report_worker_interrupts":     {"session_id"},
		"work_queue_items":             {"lead_session_id", "orchestrator_id"},
	} {
		terms := make([]string, 0, len(cols))
		for _, c := range cols {
			terms = append(terms, quoteSQLiteIdent(c)+` IN (`+retired+`)`)
		}
		if _, err := tx.Exec(`DELETE FROM ` + quoteSQLiteIdent(table) + ` WHERE ` + strings.Join(terms, " OR ")); err != nil { //nolint:gosec // SQL identifiers are quoted; row values use bound parameters or fixed predicates.
			return err
		}
	}
	for table, cols := range map[string][]string{"conversation_messages": {"sender_session_id"}, "session_interface_transition_messages": {"sender_session_id"}, "work_queue_items": {"raised_by_session_id"}} {
		for _, c := range cols {
			if _, err := tx.Exec(`UPDATE ` + quoteSQLiteIdent(table) + ` SET ` + quoteSQLiteIdent(c) + `='' WHERE ` + quoteSQLiteIdent(c) + ` IN (` + retired + `)`); err != nil { //nolint:gosec // SQL identifiers are quoted; row values use bound parameters or fixed predicates.
				return err
			}
		}
	}
	for _, path := range []string{"$.agents", "$.active"} {
		if _, err := tx.Exec(`UPDATE work_queue_pauses SET snapshot_json=json_set(snapshot_json,?,json((SELECT json_group_array(value) FROM json_each(snapshot_json,?) WHERE value NOT IN (`+retired+`)))) WHERE EXISTS(SELECT 1 FROM json_each(snapshot_json,?) WHERE value IN (`+retired+`))`, path, path, path); err != nil {
			return err
		}
	}
	return nil
}

func forkKnownHarness(h string, review bool) bool {
	allowed := forkWorkers
	if review {
		allowed = forkReviewers
	}
	for _, candidate := range strings.Split(allowed, ", ") {
		if strings.Trim(candidate, "'") == h {
			return true
		}
	}
	return false
}

func forkCleanConfig(value any, review bool) (any, bool) {
	switch v := value.(type) {
	case map[string]any:
		for _, key := range []string{"harness", "agent"} {
			if h, ok := v[key].(string); ok && !forkKnownHarness(h, review) {
				return nil, false
			}
		}
		for key, item := range v {
			if key == "env" {
				continue
			}
			clean, keep := forkCleanConfig(item, review || strings.Contains(strings.ToLower(key), "review"))
			if keep {
				v[key] = clean
			} else {
				delete(v, key)
			}
		}
		return v, true
	case []any:
		out := make([]any, 0, len(v))
		for _, item := range v {
			if clean, keep := forkCleanConfig(item, review); keep {
				out = append(out, clean)
			}
		}
		return out, true
	default:
		return value, true
	}
}

func forkPurgeConfiguration(tx *sql.Tx) error {
	for table, cols := range map[string][]string{"app_settings": {"harness_defaults", "general_agents"}, "projects": {"config"}, "work_queue_items": {"settings_json"}, "review_run": {"panel_snapshot"}, "coordination_work_requests": {"payload_json"}} {
		for _, column := range cols {
			rows, err := tx.Query(`SELECT rowid,` + quoteSQLiteIdent(column) + ` FROM ` + quoteSQLiteIdent(table) + ` WHERE ` + quoteSQLiteIdent(column) + ` IS NOT NULL AND ` + quoteSQLiteIdent(column) + `<>''`) //nolint:gosec // SQL identifiers are quoted; row values use bound parameters or fixed predicates.
			if err != nil {
				return err
			}
			type entry struct {
				id  int64
				raw string
			}
			var entries []entry
			for rows.Next() {
				var e entry
				if err := rows.Scan(&e.id, &e.raw); err != nil {
					return errors.Join(err, rows.Close()) //nolint:sqlclosecheck // Close before returning this scan error; preserve both errors.
				}
				entries = append(entries, e)
			}
			if err := rows.Err(); err != nil {
				return errors.Join(err, rows.Close())
			}
			if err := rows.Close(); err != nil {
				return err
			}
			for _, e := range entries {
				var value any
				if !json.Valid([]byte(e.raw)) {
					return fmt.Errorf("invalid %s.%s JSON", table, column)
				}
				decoder := json.NewDecoder(strings.NewReader(e.raw))
				decoder.UseNumber()
				if err := decoder.Decode(&value); err != nil {
					return fmt.Errorf("invalid %s.%s: %w", table, column, err)
				}
				original, err := json.Marshal(value)
				if err != nil {
					return err
				}
				if column == "harness_defaults" {
					if defaults, ok := value.(map[string]any); ok {
						for h := range defaults {
							if !forkKnownHarness(h, false) {
								delete(defaults, h)
							}
						}
					}
				}
				clean, keep := forkCleanConfig(value, column == "panel_snapshot")
				if !keep {
					if table == "coordination_work_requests" || table == "work_queue_items" {
						if _, err := tx.Exec(`DELETE FROM `+quoteSQLiteIdent(table)+` WHERE rowid=?`, e.id); err != nil { //nolint:gosec // SQL identifiers are quoted; row values use bound parameters or fixed predicates.
							return err
						}
						continue
					}
					clean = map[string]any{}
				}
				raw, err := json.Marshal(clean)
				if err != nil {
					return err
				}
				if bytes.Equal(raw, original) {
					continue
				}
				if table == "coordination_work_requests" || table == "work_queue_items" {
					if _, err := tx.Exec(`DELETE FROM `+quoteSQLiteIdent(table)+` WHERE rowid=?`, e.id); err != nil { //nolint:gosec // SQL identifiers are quoted; row values use bound parameters or fixed predicates.
						return err
					}
					continue
				}
				if _, err := tx.Exec(`UPDATE `+quoteSQLiteIdent(table)+` SET `+quoteSQLiteIdent(column)+`=? WHERE rowid=?`, string(raw), e.id); err != nil { //nolint:gosec // SQL identifiers are quoted; row values use bound parameters or fixed predicates.
					return err
				}
			}
		}
	}
	return nil
}
