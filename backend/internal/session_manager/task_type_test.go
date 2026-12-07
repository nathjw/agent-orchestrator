package sessionmanager

import (
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestTaskTypeDoesNotInheritImplementationDefaults(t *testing.T) {
	for _, typ := range []domain.TaskType{"", domain.TaskImplementation, domain.TaskPlanning, domain.TaskPRReview} {
		cfg := ports.SpawnConfig{TaskType: typ, Kind: domain.KindWorker, RequestedMode: domain.SessionModeChat, RequestedOutput: domain.RequestedOutputArtifact, AgentConfig: ports.AgentConfig{Permissions: domain.PermissionModeBypassPermissions}}
		rec := seedRecord(cfg, domain.ProjectConfig{AutoReview: true}, time.Now())
		implementation := typ.WithDefault() == domain.TaskImplementation
		if rec.TaskType != typ.WithDefault() || rec.AutoReviewEnabled != implementation || rec.AutoInjectCI != implementation || rec.AutoInjectReview != implementation {
			t.Fatalf("defaults leaked into %q: %+v", typ, rec)
		}
		if rec.Mode != domain.SessionModeChat || rec.RequestedOutput != domain.RequestedOutputArtifact || rec.Metadata.Permissions != domain.PermissionModeBypassPermissions {
			t.Fatalf("workflow changed execution: %+v", rec)
		}
		if rec.TerminateOnPRMerge != (typ == domain.TaskPRReview) {
			t.Fatal("review archive default lost")
		}
	}
}
