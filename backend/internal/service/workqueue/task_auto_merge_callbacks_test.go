package workqueue

import (
	"context"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

type mergeCallbackStore struct {
	*directMergeStore
	db *sqlite.Store
}

func (s *mergeCallbackStore) ListTaskAutoMergeWork(ctx context.Context, id domain.SessionID) ([]domain.CoordinationWork, error) {
	return s.db.ListTaskAutoMergeWork(ctx, id)
}
func (s *mergeCallbackStore) ListSessions(ctx context.Context, project domain.ProjectID) ([]domain.SessionRecord, error) {
	return s.db.ListSessions(ctx, project)
}

func (s *mergeCallbackStore) ListWorkSettlementSessions(ctx context.Context, project domain.ProjectID, lead domain.SessionID, callers []domain.SessionID) ([]workflow.SettlementSession, error) {
	return s.db.ListWorkSettlementSessions(ctx, project, lead, callers)
}

func TestDirectAutoMergeRetiredChildCallback(t *testing.T) {
	for _, tc := range []struct {
		name                                                                                                       string
		terminated, live, locked, stopping, unfinished, unknownWork, unknownWake, dispatching, callerLead, restore bool
		merge                                                                                                      bool
	}{
		{name: "archived caller", merge: true},
		{name: "terminated caller", terminated: true, merge: true},
		{name: "live caller", live: true},
		{name: "locked caller", locked: true},
		{name: "stopping caller", stopping: true},
		{name: "unfinished work", unfinished: true},
		{name: "unknown work delivery", unknownWork: true},
		{name: "unknown callback delivery", unknownWake: true},
		{name: "callback dispatching", dispatching: true},
		{name: "callback to live lead", callerLead: true},
		{name: "caller restored during provider refresh", restore: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, facts, sessions, merger := directFixture()
			db := sqlitetest.MustOpen(t)
			now := time.Now()
			leadRec := facts.rec
			leadRec.ProjectID = ""
			leadRec.Activity.State = domain.ActivityIdle
			leadRec.Metadata.WorkspacePath = t.TempDir()
			leadRec.CreatedAt, leadRec.UpdatedAt = now, now
			lead, err := db.CreateSession(t.Context(), leadRec)
			if err != nil {
				t.Fatal(err)
			}
			child, err := db.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindTaskAgent, TaskParentID: lead.ID, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: now, UpdatedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			caller, target := child.ID, lead.ID
			if tc.callerLead {
				caller, target = lead.ID, child.ID
			}
			work := domain.CoordinationWork{ID: "child-work", CallerSessionID: caller, TargetSessionID: target, RequestHash: "hash", Operation: "send", PayloadJSON: `{"text":"work"}`, CreatedAt: now}
			if _, _, err := db.ReserveCoordinationWork(t.Context(), work); err != nil {
				t.Fatal(err)
			}
			// Retire the caller before its target finishes; the callback stays parked.
			if tc.terminated {
				child.IsTerminated = true
				if err := db.UpdateSession(t.Context(), child); err != nil {
					t.Fatal(err)
				}
			} else if !tc.live {
				if err := db.SetTaskAgentState(t.Context(), child.ID, tc.locked, true, now); err != nil {
					t.Fatal(err)
				}
			}
			if err := db.SetTaskAgentStopPending(t.Context(), child.ID, tc.stopping); err != nil {
				t.Fatal(err)
			}
			if !tc.unfinished {
				outcome := "completed"
				if tc.unknownWork {
					outcome = "delivery_unknown"
				}
				if err := db.FinishCoordinationWork(t.Context(), work.ID, outcome, "done", "", now); err != nil {
					t.Fatal(err)
				}
			}
			if tc.unknownWake {
				if err := db.SetCoordinationWakeState(t.Context(), work.ID, "delivery_unknown", "uncertain", now); err != nil {
					t.Fatal(err)
				}
			}
			if tc.dispatching {
				if ok, err := db.BeginCoordinationWake(t.Context(), work.ID, now); err != nil || !ok {
					t.Fatal(ok, err)
				}
			}
			child, _, err = db.GetSession(t.Context(), child.ID)
			if err != nil {
				t.Fatal(err)
			}
			facts.rec = lead
			facts.policy.TaskID = lead.ID
			facts.pr.SessionID = lead.ID
			sessions.task.SessionRecord = lead
			enriched := &mergeRecoverySessions{lead: sessions, children: map[domain.SessionID]domain.Session{child.ID: {SessionRecord: child, StatusReadiness: "ready"}}}
			svc.Runtime.Sessions = enriched
			svc.Runtime.Store = &mergeCallbackStore{directMergeStore: facts, db: db}
			rows, err := db.ListTaskAutoMergeWork(t.Context(), lead.ID)
			wantRows := 1
			if tc.merge || tc.restore {
				wantRows = 0
			}
			if err != nil || len(rows) != wantRows {
				t.Errorf("work guard returned %d requests, want %d: %v", len(rows), wantRows, err)
			}
			if tc.restore {
				merger.before = func() {
					if err := db.SetTaskAgentState(t.Context(), child.ID, false, false, now); err != nil {
						t.Fatal(err)
					}
					child, _, err = db.GetSession(t.Context(), child.ID)
					if err != nil {
						t.Fatal(err)
					}
					enriched.children[child.ID] = domain.Session{SessionRecord: child, StatusReadiness: "ready"}
				}
			}
			svc.exerciseMergeGuards(t.Context(), facts)
			wantMerges := 0
			if tc.merge {
				wantMerges = 1
			}
			if merger.calls != wantMerges {
				t.Fatalf("merges=%d want=%d: %s", merger.calls, wantMerges, facts.reason)
			}
			saved, found, err := db.GetCoordinationWork(t.Context(), work.ID)
			if err != nil || !found {
				t.Fatal(found, err)
			}
			if !tc.unknownWake && !tc.dispatching && saved.WakeState != "pending" {
				t.Fatalf("merge guard modified callback: %+v", saved)
			}
			if tc.live || tc.restore {
				merger.before = nil
				if err := db.SetCoordinationWakeState(t.Context(), work.ID, "accepted", "", now); err != nil {
					t.Fatal(err)
				}
				svc.exerciseMergeGuards(t.Context(), facts)
				if merger.calls != 1 {
					t.Fatalf("accepted callback still blocks: %s", facts.reason)
				}
			}
		})
	}
}
