// Package ownedstop bounds waits for independently owned provider shutdowns.
package ownedstop

import (
	"context"
	"sync"
	"time"
)

type attempt struct {
	done chan struct{}
	ctx  context.Context
	err  error
}

// Group keeps at most one external stop in flight per owner, even if the
// provider ignores its deadline. A timeout never proves that owner stopped.
type Group struct {
	mu      sync.Mutex
	running map[string]*attempt
}

// Do starts or joins an owner stop with an independent deadline and a cancellable wait.
func (g *Group) Do(ctx context.Context, owner string, timeout time.Duration, stop func(context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	g.mu.Lock()
	a := g.running[owner]
	if a == nil {
		attemptCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
		a = &attempt{done: make(chan struct{}), ctx: attemptCtx}
		if g.running == nil {
			g.running = make(map[string]*attempt)
		}
		g.running[owner] = a
		go func() {
			defer cancel()
			a.err = stop(attemptCtx)
			if a.err == nil {
				a.err = attemptCtx.Err()
			}
			g.mu.Lock()
			delete(g.running, owner)
			close(a.done)
			g.mu.Unlock()
		}()
	}
	g.mu.Unlock()
	select {
	case <-a.done:
		return a.err
	case <-ctx.Done():
		return ctx.Err()
	case <-a.ctx.Done():
		select {
		case <-a.done:
			return a.err
		default:
			return a.ctx.Err()
		}
	}
}
