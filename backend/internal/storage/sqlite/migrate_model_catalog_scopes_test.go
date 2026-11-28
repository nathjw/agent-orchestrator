package sqlite

import "testing"

func TestMigrationPurgesScopedModelCatalogsAndKeepsDeviceCatalog(t *testing.T) {
	db := openMigratedDatabaseCopy(t, 20261128051539286)
	for _, scope := range []string{"", "@cred:anthropic_api_key", "old-project"} {
		mustExec(t, db, `INSERT INTO agent_model_catalog (agent_id, project_id, catalog_json, source, fetched_at) VALUES ('opencode', ?, '{"models":[]}', 'cli', CURRENT_TIMESTAMP)`, scope)
	}
	upTo(t, db, 20261128090007636)
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM agent_model_catalog`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("catalog count = %d, err=%v; want one device catalog", count, err)
	}
	var scope, catalog string
	if err := db.QueryRow(`SELECT project_id, catalog_json FROM agent_model_catalog`).Scan(&scope, &catalog); err != nil || scope != "" || catalog != `{"models":[]}` {
		t.Fatalf("retained catalog = (%q, %q), err=%v", scope, catalog, err)
	}
}
