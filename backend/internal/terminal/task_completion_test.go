package terminal

import (
	"context"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

type completionInputLease struct {
	*sessionmanager.Manager
	released chan struct{}
}

func (l completionInputLease) AcquireSessionInput(id domain.SessionID) (func(), bool) {
	release, ok := l.Manager.AcquireSessionInput(id)
	if !ok {
		return nil, false
	}
	return func() { release(); l.released <- struct{}{} }, true
}

type terminalCompletionEffects struct{ store *sqlite.Store }

func (terminalCompletionEffects) Prepare(context.Context, domain.TaskWorkflow, domain.TaskCommand) (func(), error) {
	return func() {}, nil
}
func (e terminalCompletionEffects) StopMember(ctx context.Context, _ domain.TaskOperation, member domain.TaskStoppedMember) error {
	_, err := e.store.MutateSessionRecord(ctx, member.SessionID, func(r *domain.SessionRecord) (bool, error) {
		r.Activity.State = domain.ActivityExited
		return true, nil
	})
	return err
}
func TestAutomaticTerminalReportsDoNotBlockCompletion(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		work      bool
	}{
		{"focus", "\x1b[I", false},
		{"device", "\x1b[?1;2c", false},
		{"cursor", "\x1b[12;40R", false},
		{"colour", "\x1b]11;rgb:0000/0000/0000\x07", false},
		{"combined reports", "\x1b[I\x1b[O", false},
		{"typed input", "hello", true},
		{"mixed input", "hello\x1b[I", true},
		{"kitty enter", "\x1b[13u", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := sqlitetest.MustOpen(t)
			now := time.Now().UTC().Add(-time.Minute)
			if err := store.UpsertProject(t.Context(), domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}); err != nil {
				t.Fatal(err)
			}
			rec, err := store.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI, FirstSignalAt: now, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now}, Metadata: domain.SessionMetadata{RuntimeLaunchID: "launch", RuntimeHandleID: "pane"}, CreatedAt: now, UpdatedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			pty := newFakePTY()
			mgr := NewManager(&fakeSource{alive: true, spawner: &fakeSpawner{ptys: []*fakePTY{pty}}}, nil, testLogger(), WithHeartbeat(0))
			defer mgr.Close()
			lease := completionInputLease{Manager: sessionmanager.New(sessionmanager.Deps{Store: store, DataDir: t.TempDir()}), released: make(chan struct{}, 1)}
			mgr.SetSessionInputLease(lease)
			conn := newFakeConn()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			go mgr.Serve(ctx, conn)
			conn.in <- clientMsg{Ch: chTerminal, ID: string(rec.ID), Type: msgOpen}
			recv(t, conn, chTerminal, msgOpened, time.Second)
			conn.in <- clientMsg{Ch: chTerminal, ID: string(rec.ID), Type: msgData, Data: base64.StdEncoding.EncodeToString([]byte(tc.raw))}
			select {
			case <-lease.released:
			case <-time.After(time.Second):
				t.Fatal("terminal write did not finish")
			}
			if string(pty.writtenBytes()) != tc.raw {
				t.Fatalf("terminal protocol bytes changed: %q", pty.writtenBytes())
			}
			task, _, err := store.GetTaskWorkflow(t.Context(), rec.ID)
			if err != nil {
				t.Fatal(err)
			}
			task, err = taskworkflow.New(store, terminalCompletionEffects{store}).Run(t.Context(), taskworkflow.Request{TaskID: rec.ID, RequestID: "complete", Command: domain.TaskComplete, Reason: "accepted", ExpectedRevision: task.Revision})
			if tc.work {
				if !errors.Is(err, domain.ErrTaskUnsettled) || task.Operation != nil {
					t.Fatalf("real input lost receipt: %+v %v", task, err)
				}
			} else if err != nil || task.Lifecycle != domain.TaskCompleted {
				t.Fatalf("automatic report blocked completion: %+v %v", task, err)
			}
		})
	}
}
