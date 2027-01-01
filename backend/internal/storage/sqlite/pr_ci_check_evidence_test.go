package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestCICheckEvidenceUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "existing", "codex", 1)
	forkExec(t, db, `INSERT INTO pr(url,session_id,head_sha,ci_state,ci_hash,updated_at) VALUES('pr','existing','A','failing','ack',CURRENT_TIMESTAMP)`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT count(*) FROM pr WHERE url='pr' AND ci_hash='ack' AND ci_check_evidence=''`, 1)
}
