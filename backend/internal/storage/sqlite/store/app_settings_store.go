package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// Daemon-owned user preferences.
//
// The row is seeded by migration, so a read is a plain SELECT and no caller has
// to handle "settings do not exist yet".

// AppSettings is the durable preference set. Field-compatible with
// service/settings.Snapshot, which the daemon wiring adapts.
type AppSettings struct {
	PromptGuidance  domain.PromptGuidance
	MemoryDirectory string
	GeneralAgents   []domain.AgentPreset
	HarnessDefaults map[string]domain.HarnessDefault
	// DefaultSessionMode is the interface a new session gets when the spawn does
	// not name one. Never applied to an existing session: only an explicit
	// interface transition changes a live session's committed mode, so
	// changing this only affects sessions created afterwards.
	DefaultSessionMode domain.SessionMode
	// SessionRetentionDays is how long an archived session is kept before the
	// daemon deletes it; 0 keeps it.
	SessionRetentionDays int
	AccountHandoff       bool
	UpdatedAt            time.Time
}

// GetAppSettings reads the preference row.
func (s *Store) GetAppSettings(ctx context.Context) (AppSettings, error) {
	row, err := s.qr.GetAppSettings(ctx)
	if err != nil {
		return AppSettings{}, fmt.Errorf("read app settings: %w", err)
	}
	defaults := make(map[string]domain.HarnessDefault)
	if err := json.Unmarshal([]byte(row.HarnessDefaults), &defaults); err != nil {
		return AppSettings{}, fmt.Errorf("read harness defaults: %w", err)
	}
	var generalAgents []domain.AgentPreset
	if err := json.Unmarshal([]byte(row.GeneralAgents), &generalAgents); err != nil {
		return AppSettings{}, fmt.Errorf("read general agents: %w", err)
	}
	var guidance domain.PromptGuidance
	if err := json.Unmarshal([]byte(row.PromptGuidance), &guidance); err != nil {
		return AppSettings{}, fmt.Errorf("read prompt guidance: %w", err)
	}
	return AppSettings{
		PromptGuidance:  guidance,
		MemoryDirectory: row.MemoryDirectory, GeneralAgents: generalAgents,
		HarnessDefaults: defaults,
		// Normalized on read: a value written by a build that knows a mode this
		// one does not must still resolve to something dispatchable.
		DefaultSessionMode:   domain.NormalizeSessionMode(row.DefaultSessionMode),
		SessionRetentionDays: int(row.SessionRetentionDays),
		AccountHandoff:       row.AccountHandoff,
		UpdatedAt:            row.UpdatedAt,
	}, nil
}

// SetGeneralAgents replaces the named launch catalog without changing role or
// harness preferences. The empty list is persisted as an array, never null.
func (s *Store) SetGeneralAgents(ctx context.Context, presets []domain.AgentPreset, now time.Time) error {
	if err := domain.ValidateAgentPresets(presets); err != nil {
		return err
	}
	if presets == nil {
		presets = []domain.AgentPreset{}
	}
	data, err := json.Marshal(presets)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.qw.SetGeneralAgents(ctx, gen.SetGeneralAgentsParams{GeneralAgents: string(data), UpdatedAt: now})
}

// SetDefaultSessionMode persists the default interface for new sessions.
func (s *Store) SetDefaultSessionMode(ctx context.Context, mode domain.SessionMode, now time.Time) error {
	if !mode.Valid() {
		return fmt.Errorf("invalid session mode %q", mode)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.qw.SetDefaultSessionMode(ctx, gen.SetDefaultSessionModeParams{
		DefaultSessionMode: mode,
		UpdatedAt:          now,
	}); err != nil {
		return fmt.Errorf("set session mode: %w", err)
	}
	return nil
}

// SetSessionRetentionDays persists how long archived sessions are kept.
func (s *Store) SetSessionRetentionDays(ctx context.Context, days int, now time.Time) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.qw.SetSessionRetentionDays(ctx, gen.SetSessionRetentionDaysParams{
		SessionRetentionDays: int64(days),
		UpdatedAt:            now,
	}); err != nil {
		return fmt.Errorf("set session retention: %w", err)
	}
	return nil
}

// SetAccountHandoff stores the usage-limit account handoff setting.
func (s *Store) SetAccountHandoff(ctx context.Context, enabled bool, now time.Time) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.qw.SetAccountHandoff(ctx, gen.SetAccountHandoffParams{
		AccountHandoff: enabled,
		UpdatedAt:      now,
	}); err != nil {
		return fmt.Errorf("set account handoff: %w", err)
	}
	return nil
}

// SetHarnessDefault updates one entry atomically so concurrent saves for other
// harnesses cannot overwrite each other. Empty values remove the override.
func (s *Store) SetHarnessDefault(ctx context.Context, agent domain.AgentHarness, value domain.HarnessDefault, now time.Time) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	path := `$."` + string(agent) + `"`
	if value.IsZero() {
		return s.qw.ResetHarnessDefault(ctx, gen.ResetHarnessDefaultParams{HarnessPath: path, UpdatedAt: now})
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return s.qw.SetHarnessDefault(ctx, gen.SetHarnessDefaultParams{HarnessPath: path, Config: string(data), UpdatedAt: now})
}

// SetMemoryDirectory persists the host folder without changing other settings.
func (s *Store) SetMemoryDirectory(ctx context.Context, directory string, now time.Time) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.qw.SetMemoryDirectory(ctx, gen.SetMemoryDirectoryParams{MemoryDirectory: directory, UpdatedAt: now})
}

// SetPromptGuidance replaces host advice while preserving unrelated preferences.
func (s *Store) SetPromptGuidance(ctx context.Context, guidance domain.PromptGuidance, now time.Time) error {
	if err := guidance.Validate(); err != nil {
		return err
	}
	data, err := json.Marshal(guidance)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.qw.SetPromptGuidance(ctx, gen.SetPromptGuidanceParams{PromptGuidance: string(data), UpdatedAt: now})
}
