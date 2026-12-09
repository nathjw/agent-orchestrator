package session

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type taskActivityCommander struct {
	fakeCommander
	readiness string
}

func (c *taskActivityCommander) SessionStatusReadiness(rec domain.SessionRecord) string {
	if rec.TaskParentID != "" {
		return c.readiness
	}
	return "ready"
}

func TestListTaskAgentActivity(t *testing.T) {
	for _, tc := range []struct {
		name      string
		child     domain.SessionRecord
		readiness string
		want      bool
	}{
		{name: "active child", child: domain.SessionRecord{Activity: domain.Activity{State: domain.ActivityActive}}, want: true},
		{name: "starting child", child: domain.SessionRecord{ProvisionState: domain.SessionProvisionProvisioning}, want: true},
		{name: "idle child", child: domain.SessionRecord{Activity: domain.Activity{State: domain.ActivityIdle}}},
		{name: "waiting child", child: domain.SessionRecord{Activity: domain.Activity{State: domain.ActivityWaitingInput}}},
		{name: "exited child", child: domain.SessionRecord{Activity: domain.Activity{State: domain.ActivityExited}}},
		{name: "archived child", child: domain.SessionRecord{TaskAgentArchived: true, Activity: domain.Activity{State: domain.ActivityActive}}},
		{name: "terminated child", child: domain.SessionRecord{IsTerminated: true, Activity: domain.Activity{State: domain.ActivityActive}}},
		{name: "unverified child", child: domain.SessionRecord{Activity: domain.Activity{State: domain.ActivityActive}}, readiness: "checking"},
		{name: "unavailable child", child: domain.SessionRecord{Activity: domain.Activity{State: domain.ActivityActive}}, readiness: "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, project := range []domain.ProjectID{"p", ""} {
				st := newFakeStore()
				st.sessions["lead"] = domain.SessionRecord{ID: "lead", ProjectID: project, Activity: domain.Activity{State: domain.ActivityIdle}}
				st.sessions["other"] = domain.SessionRecord{ID: "other", ProjectID: project}
				child := tc.child
				child.ID, child.TaskParentID, child.ProjectID = "child", "lead", project
				st.sessions[child.ID] = child
				st.sessions["idle-child"] = domain.SessionRecord{ID: "idle-child", TaskParentID: "lead", ProjectID: project, Activity: domain.Activity{State: domain.ActivityIdle}}
				readiness := tc.readiness
				if readiness == "" {
					readiness = "ready"
				}
				svc := NewWithDeps(Deps{Store: st, Manager: &taskActivityCommander{readiness: readiness}})
				// A one-row page must still include activity from omitted children.
				page, err := svc.ListPage(t.Context(), ListFilter{Limit: 1})
				if err != nil {
					t.Fatal(err)
				}
				next, err := svc.ListPage(t.Context(), ListFilter{Limit: 1, Cursor: page.NextCursor})
				if err != nil {
					t.Fatal(err)
				}
				rows := append(page.Sessions, next.Sessions...)
				if len(rows) != 2 {
					t.Fatalf("got %d task rows", len(rows))
				}
				for _, row := range rows {
					want := row.ID == "lead" && tc.want
					if row.HasActiveTaskAgent != want {
						t.Errorf("%s active = %v, want %v", row.ID, row.HasActiveTaskAgent, want)
					}
					if row.ID == "lead" && row.Activity.State != domain.ActivityIdle {
						t.Fatal("child changed lead activity")
					}
				}
			}
		})
	}
}

func TestTaskAgentActivityWithheldAcrossRecovery(t *testing.T) {
	manager := &readinessCommander{}
	st := &recoveryDuringReadStore{fakeStore: newFakeStore(), onRead: func() { manager.revision++ }}
	st.sessions["lead"] = domain.SessionRecord{ID: "lead"}
	st.sessions["child"] = domain.SessionRecord{ID: "child", TaskParentID: "lead", Activity: domain.Activity{State: domain.ActivityActive}}
	svc := NewWithDeps(Deps{Store: st, Manager: manager})
	rows, err := svc.List(t.Context(), ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].HasActiveTaskAgent {
		t.Fatalf("unverified summary: %+v", rows)
	}
}
