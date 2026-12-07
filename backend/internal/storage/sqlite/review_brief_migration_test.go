package sqlite

import "testing"

func TestReviewBriefUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "s", "codex", 1)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO review_targets(task_id,project_id,pr_url,provider,host,repo,number,snapshot_json,updated_at) VALUES('s','p','https://github.com/o/r/pull/1','github','github.com','o/r',1,'{}',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO review_requests(id,task_id,request_id,target_sha,snapshot_json,publish,created_at) VALUES('r','s','initial','head','{}',0,CURRENT_TIMESTAMP)`)
	forkCount(t, db, `SELECT COUNT(*) FROM review_requests WHERE brief=''`, 1)
	forkExec(t, db, `UPDATE review_requests SET brief='Check cancellation' WHERE id='r'`)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM review_requests WHERE brief='Check cancellation'`, 1)
}
