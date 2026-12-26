package workqueue

import "testing"

func TestLanePauseAllowsActiveWorkAndOtherLanesToAdvance(t *testing.T) {
	s, _, rt := fixture(t)
	a := view(t, s).Lanes[0].ID
	b, err := s.AddLane(t.Context(), "p", "Parallel")
	if err != nil {
		t.Fatal(err)
	}
	first := add(t, s, "first", a)
	next := add(t, s, "next", a)
	parallel := add(t, s, "parallel", b.ID)
	if err := s.SetLanePaused(t.Context(), "p", b.ID, true); err != nil {
		t.Fatal(err)
	}
	start(t, s)
	sweep(t, s, 3)
	first = read(t, s, first.ID)
	if first.Phase != "starting" || read(t, s, parallel.ID).State != "pending" {
		t.Fatal("paused lane admitted work")
	}
	if _, err := s.Launch(t.Context(), first.ID, first.Attempt, "orchestrator"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLanePaused(t.Context(), "p", a, true); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 3)
	if read(t, s, first.ID).Phase != "running" || rt.stops != 0 {
		t.Fatal("lane pause interrupted admitted work")
	}
	rt.ready[first.ID] = true
	sweep(t, s, 3)
	if read(t, s, first.ID).State != "completed" || read(t, s, next.ID).State != "pending" {
		t.Fatal("lane pause lost on completion")
	}
	if err := s.SetLanePaused(t.Context(), "p", b.ID, false); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 3)
	parallel = read(t, s, parallel.ID)
	if parallel.Phase != "starting" || read(t, s, next.ID).State != "pending" {
		t.Fatal("resumed parallel lane did not advance independently")
	}
	if _, err := s.Launch(t.Context(), parallel.ID, parallel.Attempt, "orchestrator"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLanePaused(t.Context(), "p", a, false); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 3)
	if read(t, s, next.ID).Phase != "starting" {
		t.Fatal("resuming lane failed to admit its next item")
	}
}

func TestLanePauseHoldsFollowupPRCycleUntilResume(t *testing.T) {
	s, st, rt, item := followupFixture(t)
	followupPR(t, st, item, 2)
	rt.ready[item.ID], rt.merged[item.ID] = false, false
	if err := s.SetLanePaused(t.Context(), "p", view(t, s).Lanes[0].ID, true); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 3)
	if read(t, s, item.ID).State != "completed" {
		t.Fatal("paused lane admitted a new PR cycle")
	}
	if err := s.SetLanePaused(t.Context(), "p", view(t, s).Lanes[0].ID, false); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 3)
	if got := read(t, s, item.ID); got.State != "in_progress" || got.PRCycle != item.PRCycle+1 {
		t.Fatal("resumed lane lost follow-up cycle", got)
	}
}

func TestAndroidQueuePausedLaneRestart(t *testing.T) {
	s, _, rt := fixture(t)
	lane := view(t, s).Lanes[0].ID
	first := add(t, s, "current", lane)
	next := add(t, s, "next", lane)
	start(t, s)
	sweep(t, s, 3)
	first = read(t, s, first.ID)
	if _, err := s.Launch(t.Context(), first.ID, first.Attempt, "orchestrator"); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 3)
	lead := read(t, s, first.ID).LeadSessionID
	if err := s.SetLanePaused(t.Context(), "p", lane, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 3)
	if rt.stops != 1 || read(t, s, first.ID).Phase != "paused" {
		t.Fatal("active team did not stop")
	}
	start(t, s)
	sweep(t, s, 3)
	current := read(t, s, first.ID)
	if rt.resumes != 1 || current.LeadSessionID != lead || current.State != "in_progress" || !view(t, s).Lanes[0].Paused {
		t.Fatal("restart lost lane or team ownership")
	}
	rt.ready[first.ID] = true
	sweep(t, s, 3)
	if read(t, s, first.ID).State != "completed" || read(t, s, next.ID).State != "pending" {
		t.Fatal("pause did not survive restart")
	}
}
