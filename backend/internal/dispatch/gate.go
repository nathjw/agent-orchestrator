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
	mu      sync.Mutex
	active  int
	paused  chan struct{}
	drained chan struct{}
}

// Enter never waits behind a restart. During forced takeover even nested
// dispatch must stop, while previously admitted callers still own their Leave.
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
	if g.active == 0 && g.drained != nil {
		close(g.drained)
		g.drained = nil
	}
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

// Takeover closes admission immediately and gives existing work until the
// deadline to drain. The installer stops the service before backup even if
// work remains. Never zero active: a failed install can resume this process.
func (g *Gate) Takeover(drain context.Context) bool {
	g.mu.Lock()
	if g.paused != nil {
		g.mu.Unlock()
		return false
	}
	g.paused = make(chan struct{})
	if g.active == 0 {
		g.mu.Unlock()
		return true
	}
	done := make(chan struct{})
	g.drained = done
	g.mu.Unlock()
	select {
	case <-done:
	case <-drain.Done():
	}
	return true
}

func (g *Gate) Resume() {
	g.mu.Lock()
	defer g.mu.Unlock()
	close(g.paused)
	g.paused, g.drained = nil, nil
}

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
