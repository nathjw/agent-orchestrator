// Package dispatch coordinates admission to work that must not overlap a
// daemon replacement. A gate belongs to one daemon, including its schedulers.
package dispatch

import (
	"context"
	"errors"
	"sync"
)

var ErrPaused = errors.New("dispatch paused for daemon update")

type Gate struct {
	mu     sync.Mutex
	active int
	paused chan struct{}
}

// Enter never waits behind a restart. Nested dispatch is safe because Pause
// can only succeed after every admitted operation has returned.
func (g *Gate) Enter() bool {
	if g == nil {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.paused != nil {
		return false
	}
	g.active++
	return true
}

func (g *Gate) Leave() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.active--
}

func (g *Gate) Pause() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.paused != nil || g.active != 0 {
		return false
	}
	g.paused = make(chan struct{})
	return true
}

func (g *Gate) Resume() { g.mu.Lock(); close(g.paused); g.paused = nil; g.mu.Unlock() }

// Wait lets startup recovery wait for an inherited switch without delaying
// readiness probes, which the external worker needs before it can finish.
func (g *Gate) Wait(ctx context.Context) error {
	g.mu.Lock()
	resumed := g.paused
	g.mu.Unlock()
	if resumed == nil {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-resumed:
		return nil
	}
}

// Active reports admitted operations without pausing dispatch for diagnostics.
func (g *Gate) Active() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.active != 0
}
