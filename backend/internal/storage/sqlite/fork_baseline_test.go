package sqlite

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

const forkBaselineVersion int64 = 20261128105510560

func forkExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}
func forkCount(t *testing.T, db *sql.DB, query string, want int) {
	t.Helper()
	var got int
	if err := db.QueryRow(query).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("%s = %d, want %d", query, got, want)
	}
}
func forkSession(t *testing.T, db *sql.DB, id, harness string, num int) {
	t.Helper()
	forkExec(t, db, `INSERT INTO sessions(id,project_id,num,kind,harness,session_mode,workspace_path,activity_last_at,created_at,updated_at) VALUES (?,'p',?,'worker',?,'chat','/repo',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, id, num, harness)
}
func TestForkBaselineFreshHarnessesAndDefaults(t *testing.T) {
	db := openMigratedTestDBIn(t, t.TempDir())
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	for i, h := range domain.AllHarnesses {
		forkSession(t, db, string(h), string(h), i+1)
	}
	if _, err := db.Exec(`INSERT INTO sessions(id,project_id,num,harness,activity_last_at,created_at,updated_at) VALUES('bad','p',100,'retired-harness',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`); err == nil {
		t.Fatal("unsupported harness admitted")
	}
	forkCount(t, db, `SELECT COUNT(*) FROM app_settings WHERE default_session_mode='chat'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM awake_state WHERE document='{}'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM goose_db_version WHERE version_id=20261128105510560`, 1)
}

func TestForkBaselineRejectsUnsupportedVersions(t *testing.T) {
	for _, version := range []int64{forkBaselineVersion - 1, forkBaselineVersion + 1, 99999999999999999} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			db := openMigratedTestDBIn(t, t.TempDir())
			// Model a database whose effective schema is unsupported. Leaving
			// earlier applied rows makes MAX(version_id) a supported version.
			forkExec(t, db, `DELETE FROM goose_db_version WHERE id<>(SELECT MAX(id) FROM goose_db_version)`)
			forkExec(t, db, `UPDATE goose_db_version SET version_id=?`, version)
			if err := migrate(db); err == nil {
				t.Fatalf("accepted schema %d", version)
			}
			forkCount(t, db, fmt.Sprintf("SELECT COUNT(*) FROM goose_db_version WHERE version_id=%d", version), 1)
		})
	}
}

func openForkBaselineTestDB(t *testing.T) *sql.DB {
	t.Helper()
	return openForkBaselineTestDBIn(t, t.TempDir())
}

func openForkBaselineTestDBIn(t *testing.T, dir string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "ao.db")+pragmas)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	goose.SetBaseFS(migrationsFS)
	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpTo(db, "migrations", forkBaselineVersion); err != nil {
		t.Fatal(err)
	}
	return db
}
