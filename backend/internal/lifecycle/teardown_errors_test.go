package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type failingCompletionTerminator struct {
	store     *fakeStore
	terminate bool
	err       error
}

func (k failingCompletionTerminator) ArchiveCompletedDelivery(_ context.Context, id domain.SessionID) (bool, error) {
	if k.terminate {
		rec := k.store.sessions[id]
		rec.IsTerminated = true
		k.store.sessions[id] = rec
	}
	return false, k.err
}
func TestMergeTeardownPreservesCleanupErrors(t *testing.T) {
	for _, terminate := range []bool{true, false} {
		st := newFakeStore()
		st.sessions["mer-1"] = exited("mer-1")
		m := New(st, nil)
		failure := errors.New("cleanup failed")
		m.SetCompletionTerminator(failingCompletionTerminator{store: st, terminate: terminate, err: failure})
		if err := m.terminateCompletedSession(context.Background(), "mer-1"); !errors.Is(err, failure) {
			t.Fatalf("teardown error = %v, want %v", err, failure)
		}
	}
}
