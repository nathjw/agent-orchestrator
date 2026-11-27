package sqlite

import "testing"

func TestWorkQueueCategoryMigrationDefaultsAndConstrainsExistingItems(t *testing.T) {
	db := openMigratedDatabaseCopy(t, 20261127034346318)
	for _, statement := range []string{
		`INSERT INTO projects(id,path,registered_at) VALUES('p','/queue-category-project',CURRENT_TIMESTAMP)`,
		`INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`,
		`INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','Main',1024,CURRENT_TIMESTAMP)`,
		`INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,created_at,updated_at) VALUES('legacy','p','lane',1024,'Existing brief','{}','hash',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	var category string
	if err := db.QueryRow(`SELECT category FROM work_queue_items WHERE id='legacy'`).Scan(&category); err != nil || category != "other" {
		t.Fatal("legacy default", category, err)
	}
	for _, category := range []string{"feature", "bug", "chore", "other"} {
		if _, err := db.Exec(`UPDATE work_queue_items SET category=? WHERE id='legacy'`, category); err != nil {
			t.Fatal(category, err)
		}
	}
	for _, category := range []any{"", "Feature", "custom", nil} {
		if _, err := db.Exec(`UPDATE work_queue_items SET category=? WHERE id='legacy'`, category); err == nil {
			t.Fatal("database accepted invalid category", category)
		}
	}
	if err := migrate(db); err != nil {
		t.Fatal("repeat migration", err)
	}
	downTo(t, db, 20261127034346318)
	upTo(t, db, 20261127060504173)
	if err := db.QueryRow(`SELECT category FROM work_queue_items WHERE id='legacy'`).Scan(&category); err != nil || category != "other" {
		t.Fatal("rollback lost brief", category, err)
	}
}
