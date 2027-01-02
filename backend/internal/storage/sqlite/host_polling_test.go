package sqlite

import (
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

func BenchmarkHostPolling(b *testing.B) {
	db := idleDB(b)
	idleProjects(b, db)
	idleExec(b, db, "BEGIN")
	for i := range 500 {
		idleItem(b, db, fmt.Sprintf("item-%d", i), "p")
	}
	idleSession(b, db, "direct", "p", "")
	idleExec(b, db, "COMMIT")
	st := store.NewStore(db, db)
	b.Run("ownership", func(b *testing.B) {
		for b.Loop() {
			if _, found, err := st.WorkQueueItemForSession(b.Context(), "direct"); err != nil || found {
				b.Fatal(found, err)
			}
		}
	})
	b.Run("lifecycle", func(b *testing.B) {
		for b.Loop() {
			if _, found, err := st.WorkflowHostTask(b.Context(), "direct", false); err != nil || !found {
				b.Fatal(found, err)
			}
		}
	})
}

func TestHostQueueOwnership(t *testing.T) {
	db := idleDB(t)
	idleProjects(t, db)
	idleItem(t, db, "item-one", "p")
	idleExec(t, db, "UPDATE sessions SET is_terminated=FALSE WHERE id='item-one-lead'")
	idleSession(t, db, "child", "p", "item-one-lead")
	idleSession(t, db, "launch", "p", "")
	idleExec(t, db, "UPDATE sessions SET is_terminated=FALSE WHERE id='launch'")
	idleSession(t, db, "launch-child", "p", "launch")
	idleSession(t, db, "direct", "p", "")
	idleExec(t, db, "UPDATE sessions SET client_request_id='work:queue-lead-item-one' WHERE id='launch'")
	idleExec(t, db, "UPDATE sessions SET client_request_id='fake:queue-lead-item-one' WHERE id='direct'")
	st := store.NewStore(db, db)
	plan := idlePlan(t, db, idleQuery(t, "work_queue.sql", "FindWorkQueueItemForSession"), sql.Named("session_id", "direct"))
	if !strings.Contains(plan, "queue_one_item_per_lead") || !strings.Contains(plan, "SEARCH launching") || !strings.Contains(plan, "SEARCH i USING INTEGER PRIMARY KEY") {
		t.Errorf("expected indexed lead, launch and item lookups: %s", plan)
	}
	for _, id := range []domain.SessionID{"item-one-lead", "child", "launch", "launch-child", "direct", "absent"} {
		item, ok, err := st.WorkQueueItemForSession(t.Context(), id)
		want := id != "direct" && id != "absent"
		if err != nil || ok != want || ok && item.ID != "item-one" {
			t.Errorf("session %s: item %s found=%v err=%v", id, item.ID, ok, err)
		}
	}
	idleExec(t, db, "UPDATE work_queue_items SET lead_session_id='direct' WHERE id='item-one'")
	if _, ok, err := st.WorkQueueItemForSession(t.Context(), "child"); err != nil || ok {
		t.Fatalf("previous owner retained after rebinding: found=%v err=%v", ok, err)
	}
}

func TestWorkflowHostTask(t *testing.T) {
	db := idleDB(t)
	idleProjects(t, db)
	idleSession(t, db, "direct", "p", "")
	st := store.NewStore(db, db)
	check := func() {
		t.Helper()
		full, ok, err := st.GetTaskWorkflow(t.Context(), "direct")
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
		got, ok, err := st.WorkflowHostTask(t.Context(), "direct", false)
		if err != nil || !ok || got.WorkflowRun != full.WorkflowRun || got.Epoch != full.Epoch || got.Lifecycle != full.Lifecycle ||
			got.CompletionReason != full.CompletionReason || !reflect.DeepEqual(got.CompletedAt, full.CompletedAt) || !reflect.DeepEqual(got.Operation, full.Operation) {
			t.Fatalf("host %+v, full %+v, err=%v", got, full, err)
		}
		plan, ok, err := st.WorkflowHostTask(t.Context(), "direct", true)
		if err != nil || !ok || !reflect.DeepEqual(plan, full) {
			t.Fatal("planning lost detailed state", err)
		}
	}
	check()
	idleExec(t, db, "UPDATE workflow_owners SET run_id='next' WHERE root='direct'")
	idleExec(t, db, "UPDATE task_workflows SET lifecycle='completed',completed_at=CURRENT_TIMESTAMP,completion_reason='prs_settled' WHERE task_id='direct'")
	check()
	idleExec(t, db, `INSERT INTO task_operations(id,task_id,request_id,request_hash,command,phase,epoch,created_at,updated_at)
	VALUES ('op','direct','req','hash','reopen','requested',1,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	check()
}
