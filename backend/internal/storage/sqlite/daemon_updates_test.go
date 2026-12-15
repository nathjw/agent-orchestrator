package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

func TestDaemonUpdatesUpgradeAndActivity(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, "INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)")
	forkSession(t, db, "lead", "codex", 1)
	forkExec(t, db, "INSERT INTO sessions(id,project_id,num,kind,harness,session_mode,workspace_path,task_parent_id,activity_last_at,created_at,updated_at) VALUES ('child','p',2,'worker','codex','chat','/repo','lead',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)")
	for range 2 {
		if err := goose.Up(db, "migrations"); err != nil {
			t.Fatal(err)
		}
	}
	forkCount(t, db, "SELECT COUNT(*) FROM daemon_updates", 0)
	forkCount(t, db, "SELECT COUNT(*) FROM daemon_update_requests", 0)
	forkCount(t, db, "SELECT COUNT(*) FROM sessions", 2)
	q := gen.New(db)
	check := func(want string) {
		t.Helper()
		rows, err := q.DaemonUpdateBlockers(t.Context())
		got := ""
		if len(rows) > 0 {
			got = domain.UpdateReason([]domain.UpdateBlocker{{Kind: rows[0].Kind}})
		}
		if err != nil || got != want {
			t.Fatalf("got %q, %v, want %q", got, err, want)
		}
	}
	forkExec(t, db, "UPDATE sessions SET activity_state='idle'")
	check("")
	forkExec(t, db, "UPDATE sessions SET activity_state='active' WHERE id='child'")
	check("Task agent active or waiting")
	forkExec(t, db, "UPDATE sessions SET activity_state='idle' WHERE id='child'")
	forkExec(t, db, "UPDATE sessions SET activity_state='waiting_input' WHERE id='lead'")
	check("Agent turn active or pending")
	forkExec(t, db, "UPDATE sessions SET activity_state='idle' WHERE id='lead'")
	forkExec(t, db, "INSERT INTO task_operations(id,task_id,request_id,request_hash,command,phase,epoch,created_at,updated_at) VALUES('op','lead','id','hash','archive','draining',1,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)")
	check("Job in progress")
	forkExec(t, db, "UPDATE task_operations SET phase='succeeded'")
	check("")
	forkExec(t, db, "INSERT INTO review(id,session_id,project_id,harness,created_at,updated_at) VALUES('review','lead','p','codex',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)")
	forkExec(t, db, "INSERT INTO review_run(id,review_id,session_id,harness,created_at) VALUES('run','review','lead','codex',CURRENT_TIMESTAMP)")
	check("Review in progress")
	forkExec(t, db, "UPDATE review_run SET status='completed'")
	check("")
	forkExec(t, db, "UPDATE sessions SET session_mode='tui' WHERE id='lead'")
	check("Terminal activity unknown")
	forkExec(t, db, "UPDATE sessions SET runtime_handle_id='tty' WHERE id='lead'")
	forkExec(t, db, "UPDATE review SET interface_mode='chat', reviewer_handle_id='review-chat:review', provider_conversation_id='chat-id', reviewer_activity_state='idle'")
	check("")
	project := domain.ProjectID("p")
	tty := gen.DaemonUpdateTerminalsRow{HandleID: "tty", Project: "p", Sid: "lead", Agent: "codex", Activity: "idle", Lifecycle: "open"}
	reviewer := gen.DaemonUpdateTerminalsRow{HandleID: "review-tty", Project: "p", Sid: "lead", Rid: "review", Agent: "codex", Activity: "idle", Lifecycle: "open", Reviewer: "idle"}
	child := gen.DaemonUpdateChatOwnersRow{Sid: "child", Project: &project, Harness: "codex", ActivityState: "idle"}
	terminals, err := q.DaemonUpdateTerminals(t.Context())
	require.NoError(t, err)
	require.Equal(t, []gen.DaemonUpdateTerminalsRow{tty}, terminals)
	owners, err := q.DaemonUpdateChatOwners(t.Context())
	require.NoError(t, err)
	require.ElementsMatch(t, []gen.DaemonUpdateChatOwnersRow{child, {Sid: "lead", Project: &project, Harness: "codex", ActivityState: "idle", Lifecycle: "open", Rid: "review", Reviewer: "idle"}}, owners)
	forkExec(t, db, "UPDATE review SET interface_mode='tui', reviewer_handle_id='review-tty'")
	terminals, err = q.DaemonUpdateTerminals(t.Context())
	require.NoError(t, err)
	require.ElementsMatch(t, []gen.DaemonUpdateTerminalsRow{tty, reviewer}, terminals)
	forkExec(t, db, "UPDATE review SET reviewer_handle_id=''")
	terminals, err = q.DaemonUpdateTerminals(t.Context())
	require.NoError(t, err)
	reviewer.HandleID, reviewer.Missing = "review-lead", 1
	require.ElementsMatch(t, []gen.DaemonUpdateTerminalsRow{tty, reviewer}, terminals)
	owners, err = q.DaemonUpdateChatOwners(t.Context())
	require.NoError(t, err)
	require.Equal(t, []gen.DaemonUpdateChatOwnersRow{child}, owners)
}
