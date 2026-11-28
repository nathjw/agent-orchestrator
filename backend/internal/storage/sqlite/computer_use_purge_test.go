package sqlite

import (
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"
)

func TestRetiredSettingsPurgePreservesPreferences(t *testing.T) {
	db, err := sql.Open("sqlite", databaseURI(t.TempDir())+pragmas)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	func() {
		gooseMu.Lock()
		defer gooseMu.Unlock()
		goose.SetBaseFS(migrationsFS)
		goose.SetLogger(goose.NopLogger())
		if err := goose.SetDialect("sqlite3"); err != nil {
			t.Fatal(err)
		}
		if err := goose.UpTo(db, "migrations", 20261128090007636); err != nil {
			t.Fatal(err)
		}
	}()
	if _, err := db.Exec(`UPDATE app_settings SET computer_use = 1, cloud_offering = 1, session_retention_days = 17 WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	var count, days int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('app_settings') WHERE name IN ('computer_use', 'cloud_offering')`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("retired settings columns remaining: %d", count)
	}
	if err := db.QueryRow(`SELECT session_retention_days FROM app_settings WHERE id = 1`).Scan(&days); err != nil {
		t.Fatal(err)
	}
	if days != 17 {
		t.Fatalf("retained session retention = %d, want 17", days)
	}
	if err := migrate(db); err != nil {
		t.Fatalf("repeat startup: %v", err)
	}
}
