package taskmutation

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestOwnershipSerializesTaskButNotOtherTasks(t *testing.T) {
	var gate Gate
	owner, release, err := gate.Acquire(t.Context(), "task")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	nested, endNested, err := gate.Acquire(owner, "task")
	if err != nil || nested != owner {
		t.Fatalf("nested: %v", err)
	}
	endNested()
	if !gate.Active("task") {
		t.Fatal("nested release lost outer ownership")
	}
	_, otherRelease, err := gate.Acquire(t.Context(), "other")
	if err != nil {
		t.Fatal(err)
	}
	otherRelease()

	waiting, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		_, done, err := gate.Acquire(&observedContext{Context: waiting, entered: entered}, "task")
		if done != nil {
			done()
		}
		result <- err
	}()
	<-entered
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("waiter: %v", err)
	}
	if !gate.Active("task") {
		t.Fatal("cancelled waiter released the owner")
	}
	release()
	release()
	if gate.Active("task") {
		t.Fatal("released task remains owned")
	}
	if _, _, err := gate.Acquire(owner, "task"); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired scope: %v", err)
	}
}

// Done is first read after the waiter is registered, providing a deterministic
// barrier without sleeps or assumptions about goroutine scheduling.
type observedContext struct {
	context.Context
	entered chan struct{}
	once    sync.Once
}

func (c *observedContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.entered) })
	return c.Context.Done()
}

func TestWaitersAcquireInOrderAndCancelledHeadDoesNotBlock(t *testing.T) {
	var gate Gate
	_, release, err := gate.Acquire(t.Context(), "task")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	firstCtx, cancel := context.WithCancel(t.Context())
	firstEntered := make(chan struct{})
	firstResult := make(chan error, 1)
	go func() {
		_, done, err := gate.Acquire(&observedContext{Context: firstCtx, entered: firstEntered}, "task")
		if done != nil {
			done()
		}
		firstResult <- err
	}()
	<-firstEntered
	secondEntered := make(chan struct{})
	secondResult := make(chan error, 1)
	go func() {
		_, done, err := gate.Acquire(&observedContext{Context: t.Context(), entered: secondEntered}, "task")
		if done != nil {
			done()
		}
		secondResult <- err
	}()
	<-secondEntered
	cancel()
	if err := <-firstResult; !errors.Is(err, context.Canceled) {
		t.Fatalf("first: %v", err)
	}
	release()
	if err := <-secondResult; err != nil {
		t.Fatal(err)
	}
	if gate.Active("task") {
		t.Fatal("last waiter leaked ownership")
	}
}

func TestCancelledAdmissionNeverObtainsAvailableTask(t *testing.T) {
	var gate Gate
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := gate.Acquire(ctx, "task"); !errors.Is(err, context.Canceled) {
		t.Fatalf("admission: %v", err)
	}
	if gate.Active("task") {
		t.Fatal("cancelled context reserved task")
	}
}

func TestMultipleRootsUseOrderedAdmissionAndScopedOwnership(t *testing.T) {
	var gate Gate
	owner, release, err := gate.AcquireMany(t.Context(), []domain.SessionID{"b", "a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []domain.SessionID{"a", "b"} {
		if !gate.Owns(owner, id) {
			t.Fatalf("missing scope for %s", id)
		}
		_, end, err := gate.Acquire(owner, id)
		if err != nil {
			t.Fatal(err)
		}
		end()
	}
	if _, _, err := gate.Acquire(owner, "outside"); err == nil {
		t.Fatal("expanded ownership")
	}
	done := make(chan error, 1)
	go func() {
		_, end, err := gate.AcquireMany(t.Context(), []domain.SessionID{"a", "b"})
		if end != nil {
			end()
		}
		done <- err
	}()
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, _, err := gate.Acquire(owner, "a"); !errors.Is(err, ErrExpired) {
		t.Fatalf("retained scope: %v", err)
	}
}

func TestCancelledMultiRootWaitReleasesEarlierRoots(t *testing.T) {
	var gate Gate
	_, release, err := gate.Acquire(t.Context(), "b")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, end, err := gate.AcquireMany(ctx, []domain.SessionID{"b", "a"})
		if end != nil {
			end()
		}
		done <- err
	}()
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if gate.Active("a") {
		t.Fatal("cancelled multi-root acquisition retained a root")
	}
}
