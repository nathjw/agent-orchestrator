package coordination

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

func TestQueueLaunchPromptAllowanceRequiresInternalProvenance(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Input)
		wantOK bool
	}{
		{"queue envelope at limit", func(*Input) {}, true},
		{"queue envelope too large", func(in *Input) { in.Spawn.Prompt += "x" }, false},
		{"public spawn", func(in *Input) { in.ProducerMetadata = nil }, false},
		{"public purpose is not provenance", func(in *Input) {
			in.ProducerMetadata = nil
			in.Purpose.Intent = domain.MessageIntentTaskStartRequest
		}, false},
		{"other producer", func(in *Input) { in.ProducerMetadata.SourceKind = domain.MessageSourceAgent }, false},
		{"followup", func(in *Input) { in.ProducerMetadata.Intent = domain.MessageIntentWorkflowFollowup }, false},
		{"no work item", func(in *Input) { in.ProducerMetadata.WorkItemID = "" }, false},
		{"foreign request", func(in *Input) { in.RequestID = "another-request" }, false},
		{"public spawn at limit", func(in *Input) { in.ProducerMetadata = nil; in.Spawn.Prompt = strings.Repeat("x", 102400) }, true},
		{"public spawn over limit", func(in *Input) { in.ProducerMetadata = nil; in.Spawn.Prompt = strings.Repeat("x", 102401) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, _, caller, _ := coordinationFixture(t)
			svc.d.HoldWork = func(context.Context, domain.CoordinationWork) (bool, error) { return true, nil }
			in := Input{
				RequestID: domain.WorkQueueLeadRequestID("item"), CallerSessionID: caller,
				Operation: "spawn", NotificationPolicy: "on-completion",
				ProducerMetadata: &domain.MessageMetadata{SourceKind: domain.MessageSourceQueue, Intent: domain.MessageIntentTaskStartRequest, WorkItemID: "item"},
				Spawn:            &SpawnSpec{Mode: domain.SessionModeChat, Prompt: strings.Repeat("x", 102400+4096)},
			}
			tc.change(&in)
			_, err := svc.Submit(t.Context(), in)
			if tc.wantOK && err != nil {
				t.Fatal(err)
			}
			if !tc.wantOK {
				var apiError *apierr.Error
				if !errors.As(err, &apiError) || apiError.Code != "WORK_PROMPT_REQUIRED" {
					t.Fatalf("want prompt size rejection, got %v", err)
				}
			}
		})
	}
}
