package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestPricingStatePurgePreservesUsageTables(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO usage_price_overrides(model_id,input_usd_per_mtok,output_usd_per_mtok,updated_at) VALUES('retired-price','1','2',CURRENT_TIMESTAMP)`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM sqlite_schema WHERE type='table' AND name IN ('usage_price_overrides','usage_tier_repairs')`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM sqlite_schema WHERE type='table' AND name IN ('usage_bindings','usage_sources','model_usage_events')`, 3)
}
