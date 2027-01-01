package domain

import "testing"

func TestTaskTransitionTable(t *testing.T) {
	for _, tc := range []struct {
		state                TaskLifecycle
		command              TaskCommand
		next                 TaskLifecycle
		stopped, epoch, noop bool
	}{
		{TaskOpen, TaskHold, TaskOnHold, true, false, false},
		{TaskOnHold, TaskHold, TaskOnHold, false, false, true},
		{TaskOnHold, TaskReleaseHold, TaskOpen, false, false, false},
		{TaskOnHold, TaskStopAndArchive, TaskArchived, false, false, false},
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
			if plan.Completes != (tc.state == TaskOpen && tc.command == TaskComplete) {
				t.Fatalf("unexpected completion evidence: %+v", plan)
			}
			if err != nil || plan.Next != tc.next || plan.RequireStopped != tc.stopped || plan.NewEpoch != tc.epoch || plan.Noop != tc.noop {
				t.Fatalf("transition=%+v error=%v", plan, err)
			}
		})
	}
	for _, tc := range []struct {
		state   TaskLifecycle
		command TaskCommand
	}{
		{TaskOnHold, TaskComplete}, {TaskOnHold, TaskReopen}, {TaskOnHold, TaskArchive}, {TaskCompleted, TaskHold}, {TaskArchived, TaskReleaseHold},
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

// Enumerate short command histories, rather than only isolated transitions.
// Stop proof must survive archive/restore, and a reopened epoch must establish
// its own proof before it can be completed again.
func TestTaskCommandSequencesPreserveCompletionProof(t *testing.T) {
	commands := []TaskCommand{TaskHold, TaskReleaseHold, TaskComplete, TaskArchive, TaskStopAndArchive, TaskReopen, TaskRestore}
	var walk func(TaskWorkflow, bool, int)
	walk = func(task TaskWorkflow, stopped bool, depth int) {
		if depth == 0 {
			return
		}
		for _, command := range commands {
			plan, err := PlanTaskTransition(task, command)
			if err != nil {
				continue
			}
			next, proof := task, stopped || plan.RequireStopped
			if plan.Next == TaskArchived && task.Lifecycle != TaskArchived {
				next.PreviousLifecycle = task.Lifecycle
			}
			if plan.NewEpoch {
				next.Epoch++
				if plan.Next == TaskOpen {
					proof = false
				}
			}
			next.Lifecycle = plan.Next
			if (next.Lifecycle == TaskOnHold || next.Lifecycle == TaskCompleted || next.Lifecycle == TaskArchived) && !proof {
				t.Fatalf("%+v --%s--> %+v closed without stop proof", task, command, next)
			}
			if task.Lifecycle != TaskOpen && task.Lifecycle != TaskOnHold && next.Lifecycle == TaskOpen && next.Epoch <= task.Epoch {
				t.Fatalf("%s reopened without a new work epoch", command)
			}
			if command == TaskRestore && task.Lifecycle == TaskArchived && task.PreviousLifecycle == TaskCompleted && next.Lifecycle != TaskCompleted {
				t.Fatal("history restore reopened completed execution")
			}
			walk(next, proof, depth-1)
		}
	}
	walk(TaskWorkflow{Lifecycle: TaskOpen, Epoch: 1}, false, 7)
}

func TestTaskOperationSequencesCannotReleaseUncertainEffects(t *testing.T) {
	phases := []TaskOperationPhase{TaskOperationRequested, TaskOperationDraining, TaskOperationStopping, TaskOperationCommitting, TaskOperationRecovery, TaskOperationSucceeded, TaskOperationFailed, TaskOperationCancelled}
	var walk func(TaskOperationPhase, bool, int)
	walk = func(from TaskOperationPhase, effectStarted bool, depth int) {
		if depth == 0 {
			return
		}
		for _, to := range phases {
			if ValidateTaskOperationAdvance(from, to) != nil {
				continue
			}
			if from.Terminal() || to == TaskOperationSucceeded {
				t.Fatalf("%s -> %s bypasses terminal outcome ownership", from, to)
			}
			if effectStarted && to.Terminal() {
				t.Fatalf("%s -> %s releases an uncertain external effect", from, to)
			}
			walk(to, effectStarted || to == TaskOperationStopping || to == TaskOperationRecovery, depth-1)
		}
	}
	walk(TaskOperationRequested, false, 8)
}
