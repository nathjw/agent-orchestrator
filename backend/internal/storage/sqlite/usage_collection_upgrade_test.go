package sqlite

import (
	"testing"
	"time"

	"github.com/pressly/goose/v3"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestUpgradeKeepsReportedSpendWithoutCollectingUnsupportedUsage(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	db := openMigratedTestDBIn(t, dir)
	if err := goose.DownTo(db, "migrations", 20261216060114496); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, "INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)")
	forkSession(t, db, "task", "codex", 1)
	forkExec(t, db, `INSERT INTO task_groups(id,project_id,name,name_key,request_id,original_name,max_cost_usd)
		VALUES('g','p','Group','group','request','Group',10)`)
	forkExec(t, db, "INSERT INTO task_group_memberships(task_id,group_id) VALUES('task','g')")
	forkExec(t, db, `INSERT INTO usage_bindings(id,session_id,harness,native_root_id,state,last_error_code,updated_at) VALUES
		(1,'task','external','pending','discovering','source_discovery_pending',CURRENT_TIMESTAMP),
		(2,'task','external','closed','finalizing','',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO usage_sources(id,binding_id,kind,artifact_path,state,updated_at)
		VALUES(1,2,'external_usage','/scratch/history','active',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO model_usage_events(binding_id,usage_source_id,provider_id,model_id,usage_measurement_kind,source_event_key,estimated_cost_nanos,pricing_version) VALUES
		(2,1,'openai','model','native_reported','receipt',8000000000,'external:reported'),
		(2,1,'openai','model','ao_estimated','estimate',9000000000,'catalog-v1')`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if pending, err := s.HasPendingUsageDiscovery(ctx); err != nil || pending {
		t.Errorf("pending discovery = %v, %v", pending, err)
	}
	if bindings, err := s.ListUsageDiscoveryBindings(ctx, 0, 10); err != nil || len(bindings) != 0 {
		t.Errorf("discovery bindings = %v, %v", bindings, err)
	}
	if sources, err := s.ListWatchableUsageSources(ctx); err != nil || len(sources) != 0 {
		t.Errorf("watchable sources = %v, %v", sources, err)
	}
	if ids, err := s.ListFinalizingUsageSourceIDs(ctx); err != nil || len(ids) != 0 {
		t.Errorf("finalizing sources = %v, %v", ids, err)
	}
	if _, found, err := s.GetUsageSourceForIngestion(ctx, 1); err != nil || found {
		t.Errorf("ingestion source found = %v, %v", found, err)
	}
	session, found, err := s.GetSession(ctx, "task")
	if err != nil || !found {
		t.Fatalf("load session: found=%v err=%v", found, err)
	}
	if claimed, err := s.FinalizeUsageBindingsForSessionLaunch(ctx, session.ID, session.Metadata.RuntimeLaunchID, session.Revision, time.Now()); err != nil || len(claimed) != 0 {
		t.Errorf("claimed bindings for finalization = %v, %v", claimed, err)
	}

	check := func(want float64, held bool) {
		t.Helper()
		task, err := s.TaskCostLimit(ctx, "task")
		if err != nil || task.ReportedCostUSD != want || task.GroupReached != held {
			t.Errorf("task cost = %+v, %v; want $%v held=%v", task, err, want, held)
		}
		groups, err := s.TaskGroupCosts(ctx, "p", "g")
		if err != nil || len(groups) != 1 || groups[0].ReportedCostUSD == nil || *groups[0].ReportedCostUSD != want || groups[0].Reached != held {
			t.Errorf("group costs = %+v, %v; want $%v held=%v", groups, err, want, held)
		}
	}
	check(8, false)
	now := time.Now().UTC()
	conv, err := s.CreateConversation(ctx, "conv", domain.ConversationScopeSession, "p", "task", now)
	if err != nil {
		t.Fatal(err)
	}
	amount := 2.0
	if err := s.RecordConversationUsageSample(ctx, domain.ConversationUsageSample{
		ID: "sample", ConversationID: conv.ID, Owner: domain.SessionConversationOwner("task"),
		Harness: domain.HarnessCodex, ControllerGeneration: "gen", SampledAt: now,
		CostReported: true, Usage: domain.ConversationUsage{Cost: &amount, Currency: "USD"},
	}); err != nil {
		t.Fatal(err)
	}
	check(10, true)
}
