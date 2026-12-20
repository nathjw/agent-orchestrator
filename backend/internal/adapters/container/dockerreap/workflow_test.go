package dockerreap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

// The Docker boundary is fake; lifecycle, task ownership, storage, and the
// production strict/best-effort adapter paths are real. An unreachable endpoint
// retains its container even though opportunistic cleanup returns no error.
type retainedContainerEndpoint struct {
	listErr        error
	failAfterProbe error
	owned          bool
	removals       int
}

func (e *retainedContainerEndpoint) Output(ctx context.Context, _ string, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch args[0] {
	case "ps":
		if e.listErr != nil {
			return nil, e.listErr
		}
		e.listErr = e.failAfterProbe
		if !strings.Contains(strings.Join(args, " "), "label=ao.session=p-1") {
			return nil, errors.New("wrong ownership filter")
		}
		if e.owned {
			return []byte("owned\tfalse\nshared\ttrue\n"), nil
		}
		return []byte("shared\ttrue\n"), nil
	case "rm":
		if len(args) != 3 || args[2] != "owned" {
			return nil, fmt.Errorf("removed a spared container: %v", args)
		}
		e.owned = false
		e.removals++
		return nil, nil
	default:
		return nil, fmt.Errorf("unexpected Docker command: %v", args)
	}
}

func TestTaskWorkflowRetainsOwnershipWhenDockerCannotConfirmShutdown(t *testing.T) {
	for _, command := range []domain.TaskCommand{domain.TaskComplete, domain.TaskStopAndArchive} {
		t.Run(string(command), func(t *testing.T) {
			for _, failure := range []error{errors.New("Cannot connect to the Docker daemon"), context.DeadlineExceeded} {
				t.Run(failure.Error(), func(t *testing.T) {
					store := sqlitetest.MustOpen(t)
					now := time.Now().UTC()
					workspace := t.TempDir()
					if err := store.UpsertProject(t.Context(), domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}); err != nil {
						t.Fatal(err)
					}
					rec, err := store.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityExited, LastActivityAt: now}, Metadata: domain.SessionMetadata{WorkspacePath: workspace}, CreatedAt: now, UpdatedAt: now})
					if err != nil {
						t.Fatal(err)
					}
					endpoint := &retainedContainerEndpoint{listErr: failure, owned: true}
					reaper := newWithRunner(endpoint)
					life := lifecycle.New(store, nil, lifecycle.WithContainerReaper(reaper, store))
					manager := sessionmanager.New(sessionmanager.Deps{Store: store, Lifecycle: life, DataDir: t.TempDir()})
					// Finish startup status verification without launching execution.
					if err := manager.ReconcileStartupSafety(t.Context()); err != nil {
						t.Fatal(err)
					}
					if err := manager.ReconcileBackground(t.Context()); err != nil {
						t.Fatal(err)
					}
					task, _, err := store.GetTaskWorkflow(t.Context(), rec.ID)
					if err != nil {
						t.Fatal(err)
					}
					task, err = manager.ApplyTaskCommand(t.Context(), taskworkflow.Request{TaskID: rec.ID, RequestID: "stop", Command: command, Reason: "accepted", ExpectedRevision: task.Revision})
					if !errors.Is(err, failure) || task.Lifecycle != domain.TaskOpen || task.Operation != nil {
						t.Fatalf("unavailable Docker should reject before stopping: %+v %v", task, err)
					}
					if _, found, err := store.GetTaskOperationByRequest(t.Context(), "stop"); err != nil || found {
						t.Fatalf("preflight claimed the task: found=%v err=%v", found, err)
					}
					// Docker can still disappear after a successful read-only probe.
					endpoint.listErr = nil
					endpoint.failAfterProbe = failure
					task, err = manager.ApplyTaskCommand(t.Context(), taskworkflow.Request{TaskID: rec.ID, RequestID: "stop", Command: command, Reason: "accepted", ExpectedRevision: task.Revision})
					if !errors.Is(err, failure) || task.Lifecycle != domain.TaskOpen || task.Operation == nil || task.Operation.Phase != domain.TaskOperationRecovery {
						t.Fatalf("container uncertainty accepted: %+v %v", task, err)
					}
					if !endpoint.owned || endpoint.removals != 0 {
						t.Fatal("unreachable endpoint lost its container")
					}
					current, _, err := store.GetSession(t.Context(), rec.ID)
					if err != nil || current.IsTerminated || current.Metadata.WorkspacePath != workspace {
						t.Fatalf("workspace released before shutdown: %+v %v", current, err)
					}
					if _, err := os.Stat(workspace); err != nil {
						t.Fatal(err)
					}
					members, err := store.ListTaskOperationMembers(t.Context(), task.Operation.ID)
					if err != nil || len(members) != 1 || members[0].Stopped {
						t.Fatalf("unconfirmed stop receipt: %+v %v", members, err)
					}
					endpoint.listErr = nil
					endpoint.failAfterProbe = nil
					task, err = manager.ResumeTaskOperation(t.Context(), task.Operation.ID)
					want := domain.TaskCompleted
					if command == domain.TaskStopAndArchive {
						want = domain.TaskArchived
					}
					if err != nil || task.Lifecycle != want || task.Operation != nil || endpoint.owned || endpoint.removals != 1 {
						t.Fatalf("recovery: %+v owned=%v removed=%d err=%v", task, endpoint.owned, endpoint.removals, err)
					}
				})
			}
		})
	}
}

func TestTaskContainerConfirmationAllowsInstallationWithoutDocker(t *testing.T) {
	store := sqlitetest.MustOpen(t)
	now := time.Now().UTC()
	if err := store.UpsertProject(t.Context(), domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	rec, err := store.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Activity: domain.Activity{State: domain.ActivityExited}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	endpoint := &retainedContainerEndpoint{listErr: &exec.Error{Name: "docker", Err: exec.ErrNotFound}}
	life := lifecycle.New(store, nil, lifecycle.WithContainerReaper(newWithRunner(endpoint), store))
	if err := life.CheckTaskContainers(t.Context(), rec.ID); err != nil {
		t.Fatal(err)
	}
	if err := life.ConfirmTaskContainersStopped(t.Context(), rec.ID); err != nil {
		t.Fatal(err)
	}
}
