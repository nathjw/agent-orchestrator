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
func (*hibernationSettingsStore) SetVersionRefresh(context.Context, bool, time.Time) error {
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

// Cloud is on for everyone with a configured control plane. Only the
// AO_CLOUD_OFFERING escape hatch or a missing control-plane URL turns it off.
func TestOfferingCloudEnabled(t *testing.T) {
	const url = "https://cp.example.com"
	cases := []struct {
		name     string
		offering bool // AO_CLOUD_OFFERING, on unless switched off
		cpURL    string
		want     bool
	}{
		{"default on with the baked url", true, url, true},
		{"switched off by the env", false, url, false},
		{"no control plane", true, "", false},
		{"all off", false, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			offering := Offering{CloudOffering: tc.offering, CloudControlPlaneURL: tc.cpURL}
			if got := offering.CloudEnabled(); got != tc.want {
				t.Errorf("CloudEnabled(offering=%v, url=%q) = %v, want %v", tc.offering, tc.cpURL, got, tc.want)
			}
		})
	}
}

func (*hibernationSettingsStore) SetHarnessDefault(context.Context, domain.AgentHarness, domain.HarnessDefault, time.Time) error {
	return nil
}

type versionRefreshStore struct {
	hibernationSettingsStore
	refresh bool
	reads   int
}

func (s *versionRefreshStore) GetAppSettings(context.Context) (Snapshot, error) {
	s.reads++
	return Snapshot{VersionRefresh: s.refresh}, nil
}

func (s *versionRefreshStore) SetVersionRefresh(_ context.Context, enabled bool, _ time.Time) error {
	s.refresh = enabled
	return nil
}

func TestVersionRefreshToggleIsReadOnceAndCached(t *testing.T) {
	ctx := context.Background()
	store := &versionRefreshStore{refresh: true}
	svc := New(store, nil, Offering{}, nil)
	first := svc.VersionRefreshEnabled(ctx)
	if second := svc.VersionRefreshEnabled(ctx); !first || !second || store.reads != 1 {
		t.Fatalf("enabled reads = %d, want one cached read", store.reads)
	}
	snapshot, err := svc.SetVersionRefresh(ctx, false)
	if err != nil || snapshot.VersionRefresh || svc.VersionRefreshEnabled(ctx) {
		t.Fatalf("turn off: snapshot=%+v err=%v enabled=%t", snapshot, err, svc.VersionRefreshEnabled(ctx))
	}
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
