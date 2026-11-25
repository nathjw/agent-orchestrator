// Package remotebrowser owns explicitly opened host browser views. The desktop
// receives pixels and typed controls, never a privileged web page or raw CDP.
package remotebrowser

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"sync"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Sessions verifies ownership against this daemon rather than renderer paths.
type Sessions interface {
	GetRecord(context.Context, domain.SessionID) (domain.SessionRecord, error)
}

// Service leases one remote browser per AO session with an AO-owned profile.
type Service struct {
	Sessions Sessions
	Driver   ports.RemoteBrowserDriver
	DataDir  string
	Lifetime context.Context
	mu       sync.Mutex
	leases   map[domain.SessionID]bool
}

// OpenRemoteBrowser opens a browser only for an existing, active host session.
func (s *Service) OpenRemoteBrowser(ctx context.Context, id domain.SessionID) (ports.RemoteBrowserView, error) {
	if s.Driver == nil {
		return nil, apierr.Unavailable("REMOTE_BROWSER_UNAVAILABLE", "Remote browser runtime is unavailable")
	}
	rec, err := s.Sessions.GetRecord(ctx, id)
	if err != nil {
		return nil, err
	}
	if rec.IsTerminated || rec.ExecutionBlocked() {
		return nil, apierr.Conflict("SESSION_READ_ONLY", "Restore or unlock this session before opening its browser", nil)
	}
	s.mu.Lock()
	if s.leases == nil {
		s.leases = map[domain.SessionID]bool{}
	}
	if s.leases[id] {
		s.mu.Unlock()
		return nil, apierr.Conflict("REMOTE_BROWSER_IN_USE", "This session's browser is open in another view", nil)
	}
	s.leases[id] = true
	s.mu.Unlock()
	release := func() { s.mu.Lock(); delete(s.leases, id); s.mu.Unlock() }
	profile := filepath.Join(s.DataDir, "remote-browser", fmt.Sprintf("%x", sha256.Sum256([]byte(id))))
	viewCtx, cancel := context.WithCancel(ctx)
	stopLifetime := func() bool { return false }
	if s.Lifetime != nil {
		stopLifetime = context.AfterFunc(s.Lifetime, cancel)
	}
	view, err := s.Driver.Open(viewCtx, profile)
	if err != nil {
		cancel()
		stopLifetime()
		release()
		return nil, apierr.Unavailable("REMOTE_BROWSER_START_FAILED", "Could not start remote Chromium with its sandbox. Install the ASB browser runtime and check the host configuration.")
	}
	return &leasedView{RemoteBrowserView: view, release: func() { cancel(); stopLifetime(); release() }}, nil
}

type leasedView struct {
	ports.RemoteBrowserView
	once    sync.Once
	release func()
	err     error
}

func (v *leasedView) Close() error {
	v.once.Do(func() {
		v.err = v.RemoteBrowserView.Close()
		if v.err == nil {
			v.release()
		}
	})
	return v.err
}
