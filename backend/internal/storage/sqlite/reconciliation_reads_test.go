package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// Keep the task family fixed as unrelated project and queue history grows.
func BenchmarkReconciliationReads(b *testing.B) {
	for _, n := range []int{20, 140, 500} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			db := idleDB(b)
			idleProjects(b, db)
			idleExec(b, db, "BEGIN")
			for i := range n {
				idleItem(b, db, fmt.Sprintf("item-%03d", i), "p")
			}
			idleExec(b, db, "UPDATE sessions SET is_terminated=FALSE, activity_state='idle' WHERE id='item-001-lead'")
			idleSession(b, db, "child", "p", "item-001-lead")
			idleSession(b, db, "second", "p", "item-001-lead")
			idleSession(b, db, "caller", "p", "")
			idleSession(b, db, "other", "p", "")
			idleExec(b, db, "UPDATE sessions SET prompt=printf('%.*c',1024,'x')")
			idleRequest(b, db, "owned", "caller", "child", "running", "", "pending", "")
			idleRequest(b, db, "unowned", "caller", "other", "running", "", "pending", "")
			idleExec(b, db, "COMMIT")
			st := store.NewStore(db, db)
			b.Cleanup(func() { _ = st.Close() })
			b.Run("settlement", func(b *testing.B) {
				for b.Loop() {
					if rows, err := st.ListWorkSettlementSessions(b.Context(), "p", "item-001-lead", []domain.SessionID{"caller"}); err != nil || len(rows) != 4 {
						b.Fatal(len(rows), err)
					}
				}
			})
			b.Run("session", func(b *testing.B) {
				for b.Loop() {
					if s, ok, err := st.GetSession(b.Context(), "item-001-lead"); err != nil || !ok || s.ID != "item-001-lead" {
						b.Fatal(s.ID, ok, err)
					}
				}
			})
			for _, id := range []string{"owned", "unowned"} {
				b.Run(id, func(b *testing.B) {
					for b.Loop() {
						if i, ok, err := st.WorkQueueItemForRequest(b.Context(), id); err != nil || ok != (id == "owned") || ok && i.ID != "item-001" {
							b.Fatal(i.ID, ok, err)
						}
					}
				})
			}
		})
	}
}

func TestReconciliationReadPlans(t *testing.T) {
	db := idleDB(t)
	if err := goose.DownTo(db, "migrations", 20270101142751048); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, "SELECT COUNT(*) FROM sqlite_master WHERE name='queue_by_dispatch'", 0)
	idleHistory(t, db, 20)
	idleExec(t, db, "UPDATE work_queue_items SET dispatch_id='request-'||id WHERE id < 'item-010'")
	idleRequest(t, db, "work", "item-001-lead", "missing", "running", "", "pending", "")
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	for _, analyze := range []bool{false, true} {
		if analyze {
			idleExec(t, db, "ANALYZE")
		}
		plan := idlePlan(t, db, idleQuery(t, "work_queue.sql", "FindWorkQueueItemForRequest"), sql.Named("request_id", "work"))
		if !strings.Contains(plan, "queue_by_dispatch") || !strings.Contains(plan, "queue_one_item_per_lead") || strings.Contains(plan, "SCAN i") || strings.Contains(plan, "SCAN w") {
			t.Errorf("ownership lookup lost indexed probes (analyze=%v):\n%s", analyze, plan)
		}
		plan = idlePlan(t, db, idleQuery(t, "sessions.sql", "ListWorkSettlementSessions"), sql.Named("project_id", "p"), sql.Named("lead_id", "item-001-lead"), sql.Named("caller_ids", "[]"))
		if !strings.Contains(plan, "SEARCH s USING INTEGER PRIMARY KEY") || !strings.Contains(plan, "sessions_task_parent") {
			t.Errorf("settlement lookup lost indexed probes (analyze=%v):\n%s", analyze, plan)
		}
	}
}

func TestReconciliationRequestOwnership(t *testing.T) {
	db := idleDB(t)
	idleProjects(t, db)
	for _, item := range []string{"first", "other", "longer", "launch"} {
		idleItem(t, db, item, "p")
	}
	idleExec(t, db, "UPDATE sessions SET is_terminated=FALSE, activity_state='idle' WHERE id='first-lead'")
	idleSession(t, db, "child", "p", "first-lead")
	idleSession(t, db, "restored", "p", "")
	idleSession(t, db, "unrelated", "p", "")
	idleExec(t, db, "UPDATE sessions SET client_request_id='user:queue-lead-launch' WHERE id='unrelated'")
	idleExec(t, db, "UPDATE work_queue_items SET lead_session_id='', dispatch_id='dispatch' WHERE id='launch'")
	idleExec(t, db, "UPDATE sessions SET client_request_id='work:queue-lead-launch' WHERE id='restored'")
	st := store.NewStore(db, db)
	t.Cleanup(func() { _ = st.Close() })
	for _, tc := range []struct{ id, caller, target, want string }{
		{"dispatch", "unknown", "", "launch"},
		{"queue-lead-launch", "unknown", "", "launch"},
		{"Queue-lead-launch", "unknown", "", ""},
		{"queue-lead-launch-more", "unknown", "", ""},
		{"wrong-prefix", "unrelated", "", ""},
		{"restored-caller", "restored", "", "launch"},
		{"restored-target", "unknown", "restored", "launch"},
		{"lead-caller", "first-lead", "", "first"},
		{"lead-target", "unknown", "other-lead", "other"},
		{"child-caller", "child", "", "first"},
		{"child-target", "unknown", "child", "first"},
		{"same-length", "other-lead", "first-lead", "first"},
		{"longest", "child", "longer-lead", "longer"},
		{"unowned", "unknown", "", ""},
	} {
		idleRequest(t, db, tc.id, tc.caller, tc.target, "running", "", "pending", "")
		got, ok, err := st.WorkQueueItemForRequest(t.Context(), tc.id)
		if err != nil || ok != (tc.want != "") || got.ID != tc.want || got.CancelRequested {
			t.Errorf("%s: owner=%q, found=%v, want %q: %v", tc.id, got.ID, ok, tc.want, err)
		}
	}
	idleExec(t, db, "UPDATE work_queue_items SET cancel_requested=TRUE WHERE id='first'")
	if got, ok, err := st.WorkQueueItemForRequest(t.Context(), "child-target"); err != nil || !ok || !got.CancelRequested {
		t.Fatalf("stale cancellation: %+v, %v", got, err)
	}
	if _, ok, err := st.WorkQueueItemForRequest(t.Context(), "queue-lead-first"); err != nil || ok {
		t.Fatal("a missing request must have no owner", ok, err)
	}
}

func TestWorkSettlementSnapshot(t *testing.T) {
	db := idleDB(t)
	idleProjects(t, db)
	idleSession(t, db, "retired", "p", "")
	idleSession(t, db, "unrelated", "p", "")
	idleSession(t, db, "foreign", "other", "")
	idleSession(t, db, "lead", "p", "")
	idleExec(t, db, "UPDATE sessions SET kind='orchestrator' WHERE id='retired'")
	idleExec(t, db, "UPDATE sessions SET is_terminated=FALSE,activity_state='idle' WHERE id='lead'")
	idleSession(t, db, "child", "p", "lead")
	idleExec(t, db, "UPDATE sessions SET task_agent_locked=TRUE, task_agent_archived=TRUE WHERE id='child'")
	st := store.NewStore(db, db)
	t.Cleanup(func() { _ = st.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := st.GetSession(ctx, "lead"); !errors.Is(err, context.Canceled) {
		t.Fatal("expected cancellation on first read", err)
	}
	if lead, ok, err := st.GetSession(t.Context(), "lead"); err != nil || !ok || lead.Activity.State != domain.ActivityIdle {
		t.Fatal("lead", lead.Activity.State, err)
	}
	rows, err := st.ListWorkSettlementSessions(t.Context(), "p", "lead", []domain.SessionID{"foreign", "child", "retired", "retired"})
	require.NoError(t, err)
	want := []workflow.SettlementSession{
		{ID: "retired", ProjectID: "p", Kind: domain.KindOrchestrator, IsTerminated: true, Activity: domain.ActivityExited, Mode: domain.SessionModeChat},
		{ID: "lead", ProjectID: "p", Kind: domain.KindWorker, Activity: domain.ActivityIdle, Mode: domain.SessionModeChat},
		{ID: "child", ProjectID: "p", Kind: domain.KindTaskAgent, TaskParentID: "lead", IsTerminated: true,
			TaskAgentLocked: true, TaskAgentArchived: true, Activity: domain.ActivityExited, Mode: domain.SessionModeChat},
	}
	require.Equal(t, want, rows)
	idleExec(t, db, "UPDATE sessions SET activity_state='active', conversation_checkpoint_unsettled=TRUE WHERE id='lead'")
	rows, err = st.ListWorkSettlementSessions(t.Context(), "p", "lead", nil)
	require.NoError(t, err)
	want[1].Activity, want[1].Checkpoint = domain.ActivityActive, true
	require.Equal(t, want[1:], rows)
	lead, ok, err := st.GetSession(t.Context(), "lead")
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, domain.ActivityActive, lead.Activity.State)
}
