package workqueue

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestPauseWaitsForStartupWithoutAttentionOrRepeatedWrites(t *testing.T) {
	for _, cancelItem := range []bool{false, true} {
		name := "pause"
		if cancelItem {
			name = "cancel"
		}
		t.Run(name, func(t *testing.T) {
			s, _, rt := fixture(t)
			i := add(t, s, "startup", view(t, s).Lanes[0].ID)
			start(t, s)
			sweep(t, s, 2)
			i = read(t, s, i.ID)
			rt.starting = true
			if cancelItem {
				if err := s.Cancel(t.Context(), "p", i.ID, i.Revision); err != nil {
					t.Fatal(err)
				}
			} else if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
				t.Fatal(err)
			}
			sweep(t, s, 1)
			waiting := read(t, s, i.ID)
			if waiting.State != "in_progress" || waiting.Phase != "stopping" || waiting.Error != "" {
				t.Fatalf("startup wait should retain the lane without an error: %+v", waiting)
			}
			sweep(t, s, 5)
			if got := read(t, s, i.ID); got.Revision != waiting.Revision {
				t.Fatalf("unchanged startup wait repeatedly wrote state: %+v", got)
			}
			// A lead created just before Stop still belongs to this item and must
			// finish starting before its controller can be safely stopped.
			rt.leads[i.ID] = domain.SessionRecord{ID: "late-lead", ClientRequestCommitted: true}
			sweep(t, s, 2)
			if rt.stops != 0 {
				t.Fatal("stopped a controller while its spawn was still in flight")
			}
			rt.starting = false
			sweep(t, s, 2)
			paused := read(t, s, i.ID)
			if rt.stops != 1 || paused.Error != "" || paused.LeadSessionID != "late-lead" {
				t.Fatalf("late lead was not stopped cleanly: %+v stops=%d", paused, rt.stops)
			}
			if cancelItem {
				if paused.Outcome != "cancelled" {
					t.Fatalf("cancel did not settle: %+v", paused)
				}
				return
			}
			if paused.Phase != "paused" {
				t.Fatalf("pause did not settle: %+v", paused)
			}
			sweep(t, s, 5)
			if got := read(t, s, i.ID); got.Revision != paused.Revision || rt.stops != 1 {
				t.Fatalf("paused item changed again: %+v stops=%d", got, rt.stops)
			}
			start(t, s)
			sweep(t, s, 2)
			if rt.resumes != 1 || read(t, s, i.ID).LeadSessionID != paused.LeadSessionID {
				t.Fatal("resume replaced the existing lead")
			}
		})
	}
}

func TestPauseClearsLegacyStartupWaitDiagnostic(t *testing.T) {
	s, st, rt := fixture(t)
	i := add(t, s, "legacy-wait", view(t, s).Lanes[0].ID)
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	i.Phase, i.Error = "stopping", "Waiting for task startup to settle"
	if err := st.UpdateWorkQueueItem(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
		t.Fatal(err)
	}
	rt.starting = true
	sweep(t, s, 2)
	if got := read(t, s, i.ID); got.Phase != "stopping" || got.Error != "" {
		t.Fatalf("legacy diagnostic retained: %+v", got)
	}
}
