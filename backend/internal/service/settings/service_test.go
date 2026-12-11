package settings

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

type hibernationSettingsStore struct{ err error }

func (s *hibernationSettingsStore) GetAppSettings(context.Context) (Snapshot, error) {
	return Snapshot{DefaultSessionMode: domain.SessionModeChat}, s.err
}
func (*hibernationSettingsStore) SetDefaultSessionMode(context.Context, domain.SessionMode, time.Time) error {
	return nil
}
func (*hibernationSettingsStore) SetSessionRetentionDays(context.Context, int, time.Time) error {
	return nil
}
func (*hibernationSettingsStore) SetAccountHandoff(context.Context, bool, time.Time) error {
	return nil
}

func TestChatHibernationDefaultsEnabledOnDaemonBoot(t *testing.T) {
	ctx := context.Background()
	store := &hibernationSettingsStore{}
	first := New(store, nil, Offering{}, nil)
	wantDefault := true
	if first.ChatHibernationEnabled() != wantDefault {
		t.Fatalf("new daemon chat hibernation = %v, want %v", first.ChatHibernationEnabled(), wantDefault)
	}
	snapshot, err := first.SetChatHibernationEnabled(ctx, !wantDefault)
	if err != nil || snapshot.ChatHibernationEnabled == wantDefault || first.ChatHibernationEnabled() == wantDefault {
		t.Fatalf("toggle chat hibernation: snapshot=%+v err=%v", snapshot, err)
	}
	second := New(store, nil, Offering{}, nil)
	snapshot, err = second.Get(ctx)
	if err != nil || snapshot.ChatHibernationEnabled != wantDefault || second.ChatHibernationEnabled() != wantDefault {
		t.Fatalf("restarted daemon chat hibernation default = %v: snapshot=%+v err=%v", wantDefault, snapshot, err)
	}
}

func TestDisablingChatHibernationSurvivesSettingsReadFailure(t *testing.T) {
	ctx := context.Background()
	store := &hibernationSettingsStore{}
	svc := New(store, nil, Offering{}, nil)
	if _, err := svc.SetChatHibernationEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	store.err = errors.New("database unavailable")
	if _, err := svc.SetChatHibernationEnabled(ctx, false); err == nil || svc.ChatHibernationEnabled() {
		t.Fatalf("disable after read error = %v, enabled=%v", err, svc.ChatHibernationEnabled())
	}
}

func TestOfferingFromConfigCarriesTrackerIntake(t *testing.T) {
	for _, on := range []bool{true, false} {
		got := OfferingFromConfig(config.Config{TrackerIntake: on})
		if got.TrackerIntakeEnabled != on {
			t.Errorf("OfferingFromConfig(TrackerIntake=%v).TrackerIntakeEnabled = %v, want %v", on, got.TrackerIntakeEnabled, on)
		}
	}
}

func (*hibernationSettingsStore) SetHarnessDefault(context.Context, domain.AgentHarness, domain.HarnessDefault, time.Time) error {
	return nil
}

type retentionStore struct {
	hibernationSettingsStore
	days int
}

func (s *retentionStore) GetAppSettings(context.Context) (Snapshot, error) {
	return Snapshot{SessionRetentionDays: s.days}, nil
}

func (s *retentionStore) SetSessionRetentionDays(_ context.Context, days int, _ time.Time) error {
	s.days = days
	return nil
}

// Retention is days a session stays archived; anything outside 0 (keep) to ten
// years is refused before it is stored.
func TestSessionRetentionDays(t *testing.T) {
	ctx := context.Background()
	store := &retentionStore{days: 30}
	svc := New(store, nil, Offering{}, nil)
	for _, days := range []int{-1, maxSessionRetentionDays + 1} {
		var apiErr *apierr.Error
		if _, err := svc.SetSessionRetentionDays(ctx, days); !errors.As(err, &apiErr) || apiErr.Code != "SESSION_RETENTION_INVALID" || store.days != 30 {
			t.Fatalf("days=%d: err=%v stored=%d, want SESSION_RETENTION_INVALID and no change", days, err, store.days)
		}
	}
	for _, days := range []int{0, 90} {
		if snapshot, err := svc.SetSessionRetentionDays(ctx, days); err != nil || snapshot.SessionRetentionDays != days {
			t.Fatalf("days=%d: snapshot=%+v err=%v", days, snapshot, err)
		}
	}
}

func (*hibernationSettingsStore) SetGeneralAgents(context.Context, []domain.AgentPreset, time.Time) error {
	return nil
}

func (*hibernationSettingsStore) SetMemoryDirectory(context.Context, string, time.Time) error {
	return nil
}

type memorySettingsStore struct {
	hibernationSettingsStore
	directory string
}

func (s *memorySettingsStore) GetAppSettings(context.Context) (Snapshot, error) {
	return Snapshot{MemoryDirectory: s.directory}, nil
}
func (s *memorySettingsStore) SetMemoryDirectory(_ context.Context, directory string, _ time.Time) error {
	s.directory = directory
	return nil
}
func TestMemoryDirectoryRequiresExplicitHostFolder(t *testing.T) {
	st := &memorySettingsStore{}
	svc := New(st, nil, Offering{}, nil)
	ctx := t.Context()
	if dir, err := svc.MemoryDirectory(ctx); err != nil || dir != "" {
		t.Fatal("unexpected default", dir, err)
	}
	for _, path := range []string{"relative", "/missing-memory-directory-for-test"} {
		if _, err := svc.SetMemoryDirectory(ctx, path); err == nil {
			t.Fatal("accepted invalid folder", path)
		}
	}
	dir := t.TempDir()
	got, err := svc.SetMemoryDirectory(ctx, dir)
	if err != nil || got.MemoryDirectory != dir {
		t.Fatal(got, err)
	}
	got, err = svc.SetMemoryDirectory(ctx, "")
	if err != nil || got.MemoryDirectory != "" {
		t.Fatal(got, err)
	}
}

func (*hibernationSettingsStore) SetPromptGuidance(context.Context, domain.PromptGuidance, time.Time) error {
	return nil
}
