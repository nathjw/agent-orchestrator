package remotebrowser

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type sessionReader struct {
	rec domain.SessionRecord
	err error
}

func (r sessionReader) GetRecord(context.Context, domain.SessionID) (domain.SessionRecord, error) {
	return r.rec, r.err
}

type driver struct {
	profile string
	calls   int
}

func (d *driver) Open(_ context.Context, profile string) (ports.RemoteBrowserView, error) {
	d.profile = profile
	d.calls++
	return testView{}, nil
}

type testView struct{}

func (testView) Events() <-chan ports.RemoteBrowserEvent                   { return nil }
func (testView) Command(context.Context, ports.RemoteBrowserCommand) error { return nil }
func (testView) Close() error                                              { return nil }

func TestBrowserOwnershipAndProfileIsolation(t *testing.T) {
	d := &driver{}
	root := t.TempDir()
	s := &Service{Sessions: sessionReader{err: errors.New("unknown session")}, Driver: d, DataDir: root}
	if _, err := s.OpenRemoteBrowser(t.Context(), "missing"); err == nil || d.calls != 0 {
		t.Fatal("opened missing session", err)
	}
	for _, rec := range []domain.SessionRecord{{IsTerminated: true}, {TaskAgentLocked: true}, {TaskAgentArchived: true}, {TaskAgentStopPending: true}} {
		s.Sessions = sessionReader{rec: rec}
		if _, err := s.OpenRemoteBrowser(t.Context(), "blocked"); err == nil || d.calls != 0 {
			t.Fatal("opened read-only session", err)
		}
	}
	s.Sessions = sessionReader{}
	view, err := s.OpenRemoteBrowser(t.Context(), "../../other")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(d.profile, filepath.Join(root, "remote-browser")+string(filepath.Separator)) || filepath.Base(d.profile) == "other" {
		t.Fatal("renderer ID escaped profile root", d.profile)
	}
	if _, err := s.OpenRemoteBrowser(t.Context(), "../../other"); err == nil {
		t.Fatal("duplicate provider owner")
	}
	if err := view.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenRemoteBrowser(t.Context(), "../../other"); err != nil {
		t.Fatal("closed lease not released", err)
	}
}
