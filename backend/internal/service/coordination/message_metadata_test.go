package coordination

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestWorkMetadataPersistsPurposeOwnershipAndCallbackProvenance(t *testing.T) {
	svc, st, _, caller, target := coordinationFixture(t)
	in := Input{RequestID: "metadata-work", CallerSessionID: caller, TargetSessionID: target, Operation: "send", NotificationPolicy: "on-completion", Message: "[AO completion] not a daemon result", Purpose: domain.MessagePurpose{Intent: domain.MessageIntentAnswer, Summary: "Answer from the caller"}}
	work, err := svc.Submit(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	saved, found, err := st.GetCoordinationWork(t.Context(), work.ID)
	if err != nil || !found {
		t.Fatal(found, err)
	}
	m := saved.MessageMetadata
	if m == nil || m.SourceKind != domain.MessageSourceAgent || m.Sender.SessionID != caller || m.Recipient.SessionID != target || m.Intent != domain.MessageIntentAnswer || m.RequestID != in.RequestID {
		t.Fatalf("saved metadata=%+v", m)
	}
	if _, err := svc.Submit(t.Context(), in); err != nil {
		t.Fatal("exact retry", err)
	}
	in.Purpose.Summary = "changed"
	if _, err := svc.Submit(t.Context(), in); err == nil {
		t.Fatal("changed purpose accepted as exact retry")
	}
	in.Purpose.Summary = "Answer from the caller"
	in.CallerSessionID = target
	in.TargetSessionID = caller
	if _, err := svc.Submit(t.Context(), in); err == nil {
		t.Fatal("caller ownership changed")
	}
	saved.Outcome = "delivery_unknown"
	saved.AfterRequests = []string{"child"}
	saved.ResultExcerpt = "Useful result"
	saved.ErrorMessage = "Provider rejected input"
	saved.Dependencies = []domain.CoordinationDependency{{RequestID: "child", Outcome: "failed"}}
	saved.Artifacts = []domain.CoordinationArtifact{{Path: "report.md", Href: "ao://sessions/coord/target/artifacts/report.md"}}
	result := svc.resultMetadata(t.Context(), saved)
	if result.Result == nil || result.Result.Text != saved.ResultExcerpt || result.Result.Diagnostic != saved.ErrorMessage || len(result.Result.Children) != 1 || result.Result.Children[0].Outcome != "failed" || len(result.Result.Artifacts) != 1 || result.Result.Artifacts[0] != saved.Artifacts[0] {
		t.Fatalf("result content=%+v", result.Result)
	}
	roundtrip := domain.ParseMessageMetadata(result.JSON())
	if roundtrip.Result == nil || roundtrip.Result.Text != saved.ResultExcerpt {
		t.Fatal("lost result context on persistence")
	}
	if result.SourceKind != domain.MessageSourceResult || result.Intent != domain.MessageIntentCombinedResult || result.Emitter.Kind != "daemon" || result.Subject.SessionID != target || result.Recipient.SessionID != caller || result.Sender != nil || result.ReplyTo != domain.CoordinationWorkDeliveryID(saved.ID) || result.RequestedTurnOutcome != "delivery_unknown" {
		t.Fatalf("callback=%+v", result)
	}
}

func TestSpawnCapturesRecipientWhenBound(t *testing.T) {
	svc, st, _, caller, _ := coordinationFixture(t)
	work, err := svc.Submit(t.Context(), Input{RequestID: "metadata-spawn", CallerSessionID: caller, Operation: "spawn", NotificationPolicy: "on-completion", Spawn: &SpawnSpec{ProjectID: "coord", Mode: domain.SessionModeChat, Prompt: "Create result", DisplayName: "New child"}})
	if err != nil {
		t.Fatal(err)
	}
	saved, found, err := st.GetCoordinationWork(t.Context(), work.ID)
	if err != nil || !found || saved.TargetSessionID == "" {
		t.Fatal(saved, found, err)
	}
	if saved.MessageMetadata == nil || saved.MessageMetadata.Recipient == nil || saved.MessageMetadata.Recipient.SessionID != saved.TargetSessionID || saved.MessageMetadata.Intent != domain.MessageIntentTaskStartRequest {
		t.Fatalf("spawn metadata=%+v", saved.MessageMetadata)
	}
}
