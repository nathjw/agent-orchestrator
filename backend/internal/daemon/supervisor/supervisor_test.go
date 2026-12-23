// Package supervisor_test exercises the Supervisor watchdog via in-process
// net.Pipe connections so no real OS sockets are needed.
package supervisor_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/daemon/supervisor"
)

// fakeListener queues pre-made conns and blocks (or returns a closed error)
// once the queue is drained. Close() unblocks any pending Accept().
type fakeListener struct {
	mu     sync.Mutex
	conns  []net.Conn
	closed bool
	ready  chan struct{} // signals a queued connection or listener close
}

func newFakeListener() *fakeListener {
	return &fakeListener{ready: make(chan struct{}, 1)}
}

// enqueue adds a conn for the next Accept() call.
func (fl *fakeListener) enqueue(c net.Conn) {
	fl.mu.Lock()
	fl.conns = append(fl.conns, c)
	fl.mu.Unlock()
	select {
	case fl.ready <- struct{}{}:
	default:
	}
}

func (fl *fakeListener) Accept() (net.Conn, error) {
	for {
		fl.mu.Lock()
		if fl.closed {
			fl.mu.Unlock()
			return nil, net.ErrClosed // signals Serve to stop
		}
		if len(fl.conns) > 0 {
			c := fl.conns[0]
			fl.conns = fl.conns[1:]
			fl.mu.Unlock()
			return c, nil
		}
		fl.mu.Unlock()
		// A notification can arrive immediately after Unlock. Consume one
		// and recheck the queue even when it turns out to be stale.
		<-fl.ready
	}
}

func (fl *fakeListener) Close() error {
	fl.mu.Lock()
	fl.closed = true
	fl.mu.Unlock()
	select {
	case fl.ready <- struct{}{}:
	default:
	}
	return nil
}

func (fl *fakeListener) Addr() net.Addr { return &net.UnixAddr{Name: "fake", Net: "unix"} }

// noopLogger returns a slog.Logger that discards all output.
func noopLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

const testGrace = 30 * time.Millisecond

// Exercise the grace timer with virtual time so scheduler delays cannot
// turn a reconnect inside the grace period into a late reconnect.
func testGracePeriod(t *testing.T, check func(*testing.T, *fakeListener, func() int)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		ln := newFakeListener()
		var fires atomic.Int32
		s := supervisor.New(testGrace, func() { fires.Add(1) }, noopLogger())
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() {
			if err := s.Serve(ctx, ln); err != nil {
				t.Errorf("Serve: %v", err)
			}
		}()
		check(t, ln, func() int {
			synctest.Wait()
			return int(fires.Load())
		})
	})
}

func TestNeverFiresPreConnect(t *testing.T) {
	t.Parallel()
	testGracePeriod(t, func(t *testing.T, _ *fakeListener, fires func() int) {
		time.Sleep(2 * testGrace)
		if got := fires(); got != 0 {
			t.Fatalf("callback fired %d times before any client connected", got)
		}
	})
}

func TestFiresOnceAfterGrace(t *testing.T) {
	t.Parallel()
	testGracePeriod(t, func(t *testing.T, ln *fakeListener, fires func() int) {
		server, client := net.Pipe()
		ln.enqueue(server)
		_ = client.Close()
		synctest.Wait() // Finish processing the disconnect and arm the timer.
		time.Sleep(testGrace - time.Nanosecond)
		if got := fires(); got != 0 {
			t.Fatalf("callback fired %d times before grace elapsed", got)
		}
		time.Sleep(time.Nanosecond)
		if got := fires(); got != 1 {
			t.Fatalf("expected one callback after grace, got %d", got)
		}
		time.Sleep(testGrace)
		if got := fires(); got != 1 {
			t.Fatalf("expected exactly one callback, got %d", got)
		}
	})
}

func TestReconnectWithinGraceCancels(t *testing.T) {
	t.Parallel()
	testGracePeriod(t, func(t *testing.T, ln *fakeListener, fires func() int) {
		first, client := net.Pipe()
		ln.enqueue(first)
		_ = client.Close()
		synctest.Wait()
		time.Sleep(testGrace / 2)

		second, replacement := net.Pipe()
		defer replacement.Close()
		ln.enqueue(second)
		synctest.Wait() // Reconnect before the first timer expires.
		time.Sleep(testGrace)
		if got := fires(); got != 0 {
			t.Fatalf("callback fired %d times while a client was connected", got)
		}

		_ = replacement.Close()
		synctest.Wait()
		time.Sleep(testGrace)
		if got := fires(); got != 1 {
			t.Fatalf("expected one callback after second disconnect, got %d", got)
		}
	})
}
