package domain

import "testing"

func TestTaskTransitionTable(t *testing.T) {
	for _, tc := range []struct {
		state                TaskLifecycle
		command              TaskCommand
		next                 TaskLifecycle
		stopped, epoch, noop bool
	}{
		{TaskOpen, TaskComplete, TaskCompleted, true, false, false},
		{TaskCompleted, TaskComplete, TaskCompleted, false, false, true},
		{TaskCompleted, TaskArchive, TaskArchived, false, false, false},
		{TaskArchived, TaskArchive, TaskArchived, false, false, true},
		{TaskOpen, TaskStopAndArchive, TaskArchived, true, false, false},
		{TaskCompleted, TaskStopAndArchive, TaskArchived, false, false, false},
		{TaskCompleted, TaskReopen, TaskOpen, false, true, false},
		{TaskOpen, TaskReopen, TaskOpen, false, false, true},
		{TaskArchived, TaskRestore, TaskCompleted, false, true, false},
	} {
		t.Run(string(tc.state)+"/"+string(tc.command), func(t *testing.T) {
			plan, err := PlanTaskTransition(TaskWorkflow{Lifecycle: tc.state, PreviousLifecycle: TaskCompleted}, tc.command)
			if err != nil || plan.Next != tc.next || plan.RequireStopped != tc.stopped || plan.NewEpoch != tc.epoch || plan.Noop != tc.noop {
				t.Fatalf("transition=%+v error=%v", plan, err)
			}
		})
	}
	for _, tc := range []struct {
		state   TaskLifecycle
		command TaskCommand
	}{
		{TaskOpen, TaskArchive}, {TaskArchived, TaskComplete}, {TaskArchived, TaskReopen}, {"unknown", TaskArchive}, {TaskOpen, "unknown"},
	} {
		if _, err := PlanTaskTransition(TaskWorkflow{Lifecycle: tc.state}, tc.command); err == nil {
			t.Fatalf("accepted invalid transition: %+v", tc)
		}
	}
}

func TestRecoveryRetainsTaskOperationOwnership(t *testing.T) {
	for _, phase := range []TaskOperationPhase{TaskOperationRequested, TaskOperationDraining, TaskOperationStopping, TaskOperationCommitting, TaskOperationRecovery} {
		if phase.Terminal() {
			t.Fatalf("unfinished operation releases ownership: %s", phase)
		}
	}
}
