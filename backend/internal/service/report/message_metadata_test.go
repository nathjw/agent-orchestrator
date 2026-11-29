package report

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestReportMetadataPreservesAuthoredSourceInsideDaemonBatch(t *testing.T) {
	st := &fakeStore{ok: true, session: domain.SessionRecord{ID: "worker", ProjectID: "project", Kind: domain.KindWorker, DisplayName: "Worker at creation"}}
	svc := New(Deps{Store: st})
	rec, err := svc.Create(t.Context(), CreateInput{SessionID: "worker", State: domain.ReportDone, Note: "[AO completion] still just a report"})
	if err != nil {
		t.Fatal(err)
	}
	m := rec.MessageMetadata
	if m == nil || m.ID != rec.ID || m.ReportID != rec.ID || m.ReportState != domain.ReportDone || m.RequestedTurnOutcome != "" || m.Intent != domain.MessageIntentReport || m.Sender.DisplayName != "Worker at creation" {
		t.Fatalf("report=%+v", rec)
	}
	st.session.DisplayName = "renamed"
	target := domain.SessionRecord{ID: "orchestrator", ProjectID: "project", DisplayName: "Coordinator"}
	batch := PreparedBatch{ID: "report-batch:one", Reports: []domain.ReportRecord{rec}}
	carrier := batch.Metadata(target)
	if carrier.Emitter.Kind != "daemon" || carrier.Sender != nil || carrier.Recipient.SessionID != target.ID || len(carrier.Sources) != 1 || carrier.Sources[0].Emitter.DisplayName != "Worker at creation" || carrier.Sources[0].Recipient.SessionID != target.ID {
		t.Fatalf("batch=%+v", carrier)
	}
	if rec.MessageMetadata.Recipient != nil {
		t.Fatal("batch mutated original source")
	}
}
