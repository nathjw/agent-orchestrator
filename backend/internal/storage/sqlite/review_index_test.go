package sqlite

import (
	"reflect"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

func TestCurrentHeadReviewIndexUpgrade(t *testing.T) {
	db := idleDB(t)
	if err := goose.DownTo(db, "migrations", 20261220023323771); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, "SELECT count(*) FROM sqlite_master WHERE name='review_run_current_head'", 0)
	idleProjects(t, db)
	idleSession(t, db, "lead", "p", "")
	idleExec(t, db, `INSERT INTO pr(url,session_id,head_sha,updated_at) VALUES('pr','lead','current',CURRENT_TIMESTAMP)`)
	idleExec(t, db, `INSERT INTO review(id,session_id,project_id,harness,created_at,updated_at) VALUES('review','lead','p','codex',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	idleExec(t, db, `INSERT INTO review_run(id,review_id,session_id,harness,pr_url,target_sha,status,verdict,trigger_source,created_at) VALUES
 ('a','review','lead','codex','pr','current','failed','','auto',CURRENT_TIMESTAMP),
 ('b','review','lead','codex','pr','current','completed','approved','auto',CURRENT_TIMESTAMP),
 ('c','review','lead','codex','pr','previous','failed','','auto',CURRENT_TIMESTAMP)`)
	q := gen.New(db)
	const ids = `["lead"]`
	before, err := q.ListCurrentHeadReviewRunsBySessions(t.Context(), ids)
	if err != nil || len(before) != 1 || before[0].ID != "b" || before[0].FailedAutoRuns != 1 || before[0].AutoRetryBlocked != 1 {
		t.Fatalf("before: %+v %v", before, err)
	}
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	after, err := q.ListCurrentHeadReviewRunsBySessions(t.Context(), ids)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("after: %+v %v", after, err)
	}
	for name, arg := range map[string]string{"ListCurrentHeadReviewRunsBySession": "lead", "ListCurrentHeadReviewRunsBySessions": ids} {
		plan := idlePlan(t, db, idleQuery(t, "review.sql", name), arg)
		for _, alias := range []string{"review_run", "newer", "failed", "settled"} {
			if !strings.Contains(plan, "SEARCH "+alias+" USING") {
				t.Errorf("%s scans %s:\n%s", name, alias, plan)
			}
		}
	}
}
