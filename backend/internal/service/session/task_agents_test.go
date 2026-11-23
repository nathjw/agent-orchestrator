package session

import (
	"context"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestTaskAgentsAreListedUnderTheirParentInsteadOfRootListsOrArchiveCounts(t *testing.T) {
	st := newFakeStore()
	st.sessions["p-1"] = domain.SessionRecord{ID: "p-1", ProjectID: "p", Kind: domain.KindWorker}
	st.sessions["p-2"] = domain.SessionRecord{ID: "p-2", ProjectID: "p", Kind: domain.KindTaskAgent, TaskParentID: "p-1", DisplayName: "First review"}
	st.sessions["p-3"] = domain.SessionRecord{ID: "p-3", ProjectID: "p", Kind: domain.KindTaskAgent, TaskParentID: "p-1", TaskAgentArchived: true, TaskAgentLocked: true}
	st.sessions["p-4"] = domain.SessionRecord{ID: "p-4", ProjectID: "p", Kind: domain.KindWorker, IsTerminated: true}
	svc := &Service{store: st}
	active := true
	page, err := svc.ListPage(context.Background(), ListFilter{Active: &active})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Sessions) != 1 || page.Sessions[0].ID != "p-1" || page.Archived.Total != 1 {
		t.Fatalf("root tasks/archive count include extra agents: %+v", page)
	}
	agents, err := svc.TaskAgents(context.Background(), "p-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(agents) != 2 {
		t.Fatalf("task agent roster lost archived history: %+v", agents)
	}
}

func TestTaskAgentProjectTeardownStopsExtrasBeforeTheirParents(t *testing.T) {
	st := newFakeStore()
	st.sessions["p-1"] = domain.SessionRecord{ID: "p-1", ProjectID: "p", Kind: domain.KindWorker}
	st.sessions["p-2"] = domain.SessionRecord{ID: "p-2", ProjectID: "p", Kind: domain.KindTaskAgent, TaskParentID: "p-1"}
	commands := &fakeCommander{}
	svc := &Service{store: st, manager: commands}
	if err := svc.TeardownProject(context.Background(), "p"); err != nil {
		t.Fatal(err)
	}
	if len(commands.killed) != 2 || commands.killed[0] != "p-2" || commands.killed[1] != "p-1" {
		t.Fatalf("teardown raced parent and child: %v", commands.killed)
	}
}
