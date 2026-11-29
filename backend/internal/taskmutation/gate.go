// Package taskmutation coordinates task-wide mutation ownership. Callers resolve
// an agent to its immutable root before admission. It does not decide lifecycle
// policy or hold a database transaction while waiting.
package taskmutation

import (
	"context"
	"errors"
	"sort"
	"sync"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// ErrExpired rejects reuse of ownership after its release.
var ErrExpired = errors.New("task mutation ownership has expired")

type scopeKey struct{}
type scopesKey struct{}
type scopes map[domain.SessionID]*scope

type scope struct {
	gate   *Gate
	task   domain.SessionID
	active bool // protected by gate.mu
}

type waiter struct {
	ready chan struct{}
	scope *scope
}

type entry struct {
	owner   *scope
	waiters []*waiter
}

// Gate is a zero-value-ready FIFO admission gate. The scoped context authorizes
// nested calls belonging to the admitted operation. It must not be retained by
// background work after release. Concurrent steps within one operation still
// require narrow transactional writes with revision/generation conditions.
type Gate struct {
	mu      sync.Mutex
	tasks   map[domain.SessionID]*entry
	changes map[domain.SessionID]*change
}

// Acquire waits for ownership, respecting cancellation before and after queue
// admission. The idempotent release invalidates the scope before admitting the
// next waiter. A nested acquisition does not extend the outer owner's lifetime.
func (g *Gate) Acquire(ctx context.Context, task domain.SessionID) (context.Context, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if task == "" {
		return nil, nil, errors.New("task mutation requires a root task id")
	}
	g.mu.Lock()
	if group, ok := ctx.Value(scopesKey{}).(scopes); ok {
		inherited := group[task]
		if inherited == nil || inherited.gate != g {
			g.mu.Unlock()
			return nil, nil, errors.New("nested task mutation is outside the admitted task set")
		}
		if !inherited.active {
			g.mu.Unlock()
			return nil, nil, ErrExpired
		}
		g.mu.Unlock()
		return ctx, func() {}, nil
	}
	if inherited, ok := ctx.Value(scopeKey{}).(*scope); ok && inherited.gate == g {
		if !inherited.active {
			g.mu.Unlock()
			return nil, nil, ErrExpired
		}
		if inherited.task != task {
			g.mu.Unlock()
			return nil, nil, errors.New("nested task mutation cannot acquire a different task")
		}
		g.mu.Unlock()
		return ctx, func() {}, nil
	}
	if g.tasks == nil {
		g.tasks = make(map[domain.SessionID]*entry)
	}
	e := g.tasks[task]
	if e == nil {
		e = &entry{}
		g.tasks[task] = e
	}
	owner := &scope{gate: g, task: task}
	w := &waiter{ready: make(chan struct{}), scope: owner}
	if e.owner == nil {
		e.owner, owner.active = owner, true
		close(w.ready)
	} else {
		e.waiters = append(e.waiters, w)
	}
	g.mu.Unlock()

	select {
	case <-w.ready:
		if err := ctx.Err(); err != nil {
			g.release(owner)
			return nil, nil, err
		}
		return context.WithValue(ctx, scopeKey{}, owner), sync.OnceFunc(func() { g.release(owner) }), nil
	case <-ctx.Done():
		g.mu.Lock()
		if e.owner == owner {
			g.releaseLocked(owner)
		} else {
			for i, candidate := range e.waiters {
				if candidate == w {
					e.waiters = append(e.waiters[:i], e.waiters[i+1:]...)
					break
				}
			}
		}
		g.mu.Unlock()
		return nil, nil, ctx.Err()
	}
}

func (g *Gate) release(owner *scope) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.releaseLocked(owner)
}

func (g *Gate) releaseLocked(owner *scope) {
	e := g.tasks[owner.task]
	if e == nil || e.owner != owner {
		return
	}
	owner.active = false
	if len(e.waiters) == 0 {
		delete(g.tasks, owner.task)
		return
	}
	next := e.waiters[0]
	e.waiters = e.waiters[1:]
	e.owner, next.scope.active = next.scope, true
	close(next.ready)
}

// Active is diagnostic only. Mutation permission always requires Acquire.
func (g *Gate) Active(task domain.SessionID) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.tasks[task] != nil
}

// Watch registers before a durable-owner read, avoiding a lost wake between
// checking ownership and releasing the short physical lock. The caller must
// unregister on cancellation. Signals are hints: admission always rereads.
func (g *Gate) Watch(task domain.SessionID) (<-chan struct{}, func()) {
	g.mu.Lock()
	if g.changes == nil {
		g.changes = make(map[domain.SessionID]*change)
	}
	c := g.changes[task]
	if c == nil {
		c = &change{ready: make(chan struct{})}
		g.changes[task] = c
	}
	c.readers++
	g.mu.Unlock()
	return c.ready, sync.OnceFunc(func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		c.readers--
		if c.readers == 0 && g.changes[task] == c {
			delete(g.changes, task)
		}
	})
}

type change struct {
	ready   chan struct{}
	readers int
}

// Signal wakes durable-owner waiters so they can revalidate state.
func (g *Gate) Signal(task domain.SessionID) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if c := g.changes[task]; c != nil {
		delete(g.changes, task)
		close(c.ready)
	}
}

// Owns only reports an active scoped physical acquisition. It does not grant
// authority to reuse a scope after release.
func (g *Gate) Owns(ctx context.Context, task domain.SessionID) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	s, ok := ctx.Value(scopeKey{}).(*scope)
	if group, hasGroup := ctx.Value(scopesKey{}).(scopes); hasGroup {
		s, ok = group[task]
	}
	return ok && s.gate == g && s.task == task && s.active
}

// AcquireMany reserves immutable roots in lexical order. A cross-task write
// must declare its full set before taking any service or database mutex.
func (g *Gate) AcquireMany(ctx context.Context, tasks []domain.SessionID) (context.Context, func(), error) {
	unique := map[domain.SessionID]bool{}
	for _, id := range tasks {
		if id != "" {
			unique[id] = true
		}
	}
	ids := make([]domain.SessionID, 0, len(unique))
	for id := range unique {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if len(ids) == 0 {
		return nil, nil, errors.New("task mutation requires a root task id")
	}
	if len(ids) == 1 {
		return g.Acquire(ctx, ids[0])
	}
	if ctx.Value(scopeKey{}) != nil || ctx.Value(scopesKey{}) != nil {
		for _, id := range ids {
			if !g.Owns(ctx, id) {
				return nil, nil, errors.New("nested task mutation cannot expand its task set")
			}
		}
		return ctx, func() {}, nil
	}
	group := scopes{}
	var releases []func()
	release := sync.OnceFunc(func() {
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
	})
	for _, id := range ids {
		scoped, end, err := g.Acquire(ctx, id)
		if err != nil {
			release()
			return nil, nil, err
		}
		releases = append(releases, end)
		owner, ok := scoped.Value(scopeKey{}).(*scope)
		if !ok {
			release()
			return nil, nil, errors.New("task mutation scope missing after acquisition")
		}
		group[id] = owner
	}
	return context.WithValue(ctx, scopesKey{}, group), release, nil
}
