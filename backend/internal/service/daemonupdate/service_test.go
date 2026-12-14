package daemonupdate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

type fakeInstaller struct {
	offer                           Offer
	checks, stages, submits, cleans int
	stage                           func()
	failure                         error
	result                          string
}

func (f *fakeInstaller) Check(context.Context) (Offer, error) { f.checks++; return f.offer, nil }
func (f *fakeInstaller) Stage(context.Context, Offer, string) error {
	f.stages++
	if f.stage != nil {
		f.stage()
	}
	return nil
}
func (f *fakeInstaller) Submit(context.Context, Offer, string) error  { f.submits++; return f.failure }
func (f *fakeInstaller) Result(context.Context, Offer, string) string { return f.result }
func (f *fakeInstaller) Clean(string)                                 { f.cleans++ }

func testFeed(tag string) Feed {
	f := Feed{FormatVersion: 1, Publisher: publisher, Component: "daemon", Tag: tag, Version: tag[1:], Channel: "stable", ReleaseNotes: "Changes", SourceCommit: strings.Repeat("a", 40), SchemaCompatibility: "ao-sqlite-" + strings.Repeat("b", 40),
		Targets: []Target{{target, "ao-daemon-" + tag + "-linux-x64.tar.gz", 42, strings.Repeat("c", 64)}}}
	f.APICompatibility.Min = 1
	f.APICompatibility.Max = 1
	return f
}

func setup(t *testing.T) (Config, *fakeInstaller) {
	t.Helper()
	o, err := testFeed("v1.10.0").selectTarget("v1.10.0")
	require.NoError(t, err)
	f := &fakeInstaller{offer: o}
	return Config{HostID: "host", Mode: Bare, Installed: Offer{Tag: "v1.9.0"}, Store: sqlitetest.MustOpen(t), Gate: new(dispatch.Gate), Blocker: func(context.Context) string { return "" }, Installer: f}, f
}

func start(t *testing.T, c Config) *Service {
	t.Helper()
	s, err := New(t.Context(), c)
	require.NoError(t, err)
	s.step(t.Context())
	return s
}

func TestChecksWithoutClientsAndPins(t *testing.T) {
	c, f := setup(t)
	now := time.Unix(12345, 0)
	c.Now = func() time.Time { return now }
	s := start(t, c)
	require.False(t, s.Status().Auto)
	require.Equal(t, f.offer, s.Status().Offered)
	now = now.Add(checkInterval - time.Second)
	s = start(t, c)
	require.Equal(t, 1, f.checks)
	now = now.Add(time.Second)
	f.offer.Tag = "v1.0.0"
	s.step(t.Context())
	require.Equal(t, 2, f.checks)
	require.Empty(t, s.Status().Offered)
	require.Zero(t, f.stages)
	c.Installed.Tag = "dev"
	s = start(t, c)
	require.Equal(t, Pinned, s.Status().Mode)
	require.ErrorIs(t, s.Request(t.Context(), "host", "id", "v1.10.0", nil), ErrConflict)
	require.Equal(t, 2, f.checks)
}

func TestRequestRaceAndRecovery(t *testing.T) {
	c, f := setup(t)
	ctx := t.Context()
	busy := ""
	c.Blocker = func(context.Context) string { return busy }
	s := start(t, c)
	apply := func(host, id, tag string) error { return s.Request(ctx, host, id, tag, nil) }
	require.ErrorIs(t, apply("other", "1", f.offer.Tag), ErrConflict)
	require.ErrorIs(t, apply("host", "1", "v1.0.1"), ErrConflict)
	require.ErrorIs(t, apply("host", "", f.offer.Tag), ErrInvalid)
	require.NoError(t, apply("host", "1", f.offer.Tag))
	require.NoError(t, apply("host", "1", f.offer.Tag))
	require.ErrorIs(t, apply("host", "1", "v1.0.2"), ErrConflict)
	require.ErrorIs(t, apply("host", "2", f.offer.Tag), ErrConflict)
	f.stage = func() { busy = "Task agent active" }
	s.step(ctx)
	require.Equal(t, busy, s.Status().Reason)
	require.True(t, c.Gate.Enter(), "unsafe attempt must release the fence")
	busy = ""
	f.stage = nil
	s.step(ctx)
	require.Equal(t, "Dispatch in progress", s.Status().Reason)
	require.Zero(t, f.submits)
	c.Gate.Leave()
	s.step(ctx)
	require.Equal(t, "switching", s.Status().Phase)
	require.False(t, c.Gate.Enter())
	require.Equal(t, 1, f.submits)
	c.Gate = new(dispatch.Gate)
	c.Installed = f.offer
	s = start(t, c)
	require.False(t, c.Gate.Enter(), "restart alone cannot confirm success")
	f.result = "ready"
	s.step(ctx)
	require.True(t, c.Gate.Enter())
	c.Gate.Leave()
	require.Equal(t, "ready", s.Status().LastResult)
	require.NoError(t, apply("host", "1", f.offer.Tag))
	require.Equal(t, 1, f.submits)
	require.Empty(t, s.Status().Offered)
}

func TestAutoDefersAndAborts(t *testing.T) {
	c, f := setup(t)
	ctx := t.Context()
	blocked := "Unknown terminal"
	c.Blocker = func(context.Context) string { return blocked }
	s := start(t, c)
	enabled := true
	require.NoError(t, s.Request(ctx, "host", "opt-in", f.offer.Tag, &enabled))
	s = start(t, c)
	require.True(t, s.Status().Automatic)
	require.Equal(t, "deferred", s.Status().Phase)
	require.Equal(t, blocked, s.Status().Reason)
	require.Zero(t, f.stages)
	blocked = ""
	f.failure = errors.New("wrapper exited after systemd accepted the job")
	s.step(ctx)
	s.step(ctx) // The named unit is still active.
	require.Equal(t, "switching", s.Status().Phase)
	require.False(t, c.Gate.Enter())
	require.Zero(t, f.cleans)
	f.result = "interrupted" // Worker gone and no switch.
	s.step(ctx)
	require.Equal(t, 1, f.cleans)
	require.Equal(t, "submission-failed", s.Status().LastResult)
	require.True(t, c.Gate.Enter())
	c.Gate.Leave()
	s.step(ctx)
	require.Equal(t, 1, f.submits, "avoid automatic retry loops")
	enabled = false
	require.NoError(t, s.Request(ctx, "host", "opt-out", f.offer.Tag, &enabled))
	require.ErrorIs(t, s.Request(ctx, "host", "opt-in", f.offer.Tag, &enabled), ErrConflict)
	require.False(t, start(t, c).Status().Auto)
	c.HostID = "another"
	require.Empty(t, start(t, c).Status().LastResult)
}

func TestInterruptedStageDoesNotResubmit(t *testing.T) {
	c, f := setup(t)
	s := start(t, c)
	ctx := t.Context()
	require.NoError(t, s.Request(ctx, "host", "r", f.offer.Tag, nil))
	stopped, cancel := context.WithCancel(ctx)
	defer cancel()
	f.stage = cancel
	s.step(stopped)
	require.Zero(t, f.submits)
	s = start(t, c)
	require.Equal(t, "interrupted", s.Status().LastResult)
	require.NoError(t, s.Request(ctx, "host", "r", f.offer.Tag, nil))
	require.Equal(t, "idle", s.Status().Phase)
	require.True(t, c.Gate.Enter())
	c.Gate.Leave()
}

func TestASBExclusiveHandoff(t *testing.T) {
	c, f := setup(t)
	c.Mode = ASB
	ctx := t.Context()
	s := start(t, c)
	feed := testFeed(f.offer.Tag)
	msg := HostMessage{HostID: "host", Action: "publish", Feed: &feed}
	require.NoError(t, s.Host(ctx, msg))
	require.NoError(t, s.Request(ctx, "host", "manual", feed.Tag, nil))
	s.step(ctx)
	require.ErrorIs(t, s.Host(ctx, msg), ErrConflict)
	msg = HostMessage{HostID: "host", Action: "claim", Transaction: s.Status().Transaction, Tag: feed.Tag}
	require.True(t, c.Gate.Enter())
	require.ErrorIs(t, s.Host(ctx, msg), ErrConflict)
	c.Gate.Leave()
	require.NoError(t, s.Host(ctx, msg))
	require.ErrorIs(t, s.Host(ctx, msg), ErrConflict)
	msg.Action, msg.Result = "result", "ready"
	require.ErrorIs(t, s.Host(ctx, msg), ErrConflict)
	require.False(t, c.Gate.Enter())
	c.Gate = new(dispatch.Gate)
	c.Installed = f.offer
	s = start(t, c)
	require.False(t, c.Gate.Enter())
	require.NoError(t, s.Host(ctx, msg))
	require.NoError(t, s.Host(ctx, msg))
	require.True(t, c.Gate.Enter())
	c.Gate.Leave()
	require.Equal(t, "ready", s.Status().LastResult)
	require.Zero(t, f.checks+f.stages+f.submits)
}

type workerInstaller struct {
	*fakeInstaller
	worker *bare
}

func (w workerInstaller) Result(ctx context.Context, o Offer, tx string) string {
	return w.worker.Result(ctx, o, tx)
}

func TestUnverifiedSwitchStaysPaused(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("systemd user manager")
	}
	for _, outcome := range []string{"ready", "rolled-back"} {
		t.Run(outcome, func(t *testing.T) {
			c, f := setup(t)
			original := c.Installed
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			require.NoError(t, os.WriteFile(filepath.Join(dir, "systemctl"), []byte(`#!/bin/sh
[ "$1 $2 $3" = "--user show ao-update-$TX.service" ] || exit 1
echo ActiveState=$UNIT
`), 0700))
			worker := &bare{root: dir, current: original}
			c.Installer = workerInstaller{f, worker}
			f.failure = errors.New("lost submission reply")
			ctx := t.Context()
			s := start(t, c)
			require.NoError(t, s.Request(ctx, "host", "r", f.offer.Tag, nil))
			tx := s.Status().Transaction
			t.Setenv("TX", tx)
			t.Setenv("UNIT", "active")
			s.step(ctx)
			s.step(ctx)
			require.False(t, c.Gate.Enter())
			require.Zero(t, f.cleans)
			status := func(phase string) {
				data := fmt.Appendf(nil, `{"tag":%q,"transaction":%q,"phase":%q}`, f.offer.Tag, tx, phase)
				require.NoError(t, os.WriteFile(filepath.Join(dir, "update-status.json"), data, 0600))
			}
			status("starting")
			t.Setenv("UNIT", "failed")
			c.Installed, worker.current = f.offer, f.offer
			unowned := c
			unowned.Mode, unowned.Gate = Pinned, new(dispatch.Gate)
			_, err := New(ctx, unowned)
			require.ErrorContains(t, err, "ownership")
			for range 2 {
				c.Gate = new(dispatch.Gate)
				s = start(t, c)
				require.False(t, c.Gate.Enter())
				require.Equal(t, "switching", s.Status().Phase)
				require.Contains(t, s.Status().Reason, "Recovery required")
				require.Zero(t, f.cleans)
			}
			status(outcome)
			if outcome == "rolled-back" {
				// The same version with a different receipt is not the original.
				other := original
				other.SHA256 = "different"
				c.Installed, worker.current = other, other
				c.Gate = new(dispatch.Gate)
				s = start(t, c)
				require.False(t, c.Gate.Enter())
				require.Contains(t, s.Status().Reason, "Recovery required")
				c.Installed, worker.current = original, original
				c.Gate = new(dispatch.Gate)
				s = start(t, c)
			} else {
				s.step(ctx)
			}
			require.Equal(t, outcome, s.Status().LastResult)
			require.True(t, c.Gate.Enter())
			c.Gate.Leave()
			require.Equal(t, 1, f.cleans)
		})
	}
}

func claimedASB(t *testing.T) (Config, HostMessage, Offer) {
	t.Helper()
	c, f := setup(t)
	c.Mode, c.Installer = ASB, nil
	ctx := t.Context()
	s := start(t, c)
	feed := testFeed(f.offer.Tag)
	require.NoError(t, s.Host(ctx, HostMessage{HostID: c.HostID, Action: "publish", Feed: &feed}))
	require.NoError(t, s.Request(ctx, c.HostID, "manual", feed.Tag, nil))
	m := HostMessage{HostID: c.HostID, Action: "claim", Transaction: s.Status().Transaction, Tag: feed.Tag}
	require.NoError(t, s.Host(ctx, m))
	require.False(t, c.Gate.Enter())
	m.Action = "result"
	return c, m, f.offer
}

func TestASBRecoveryKeepsClaim(t *testing.T) {
	for _, result := range []string{"rolled-back", "failed", "interrupted", "ready"} {
		t.Run(result, func(t *testing.T) {
			ctx := t.Context()
			c, m, candidate := claimedASB(t)
			original := c.Installed
			c.Installed, c.Gate = candidate, new(dispatch.Gate)
			s := start(t, c)
			m.Result = "recovery-required"
			require.NoError(t, s.Host(ctx, m))
			require.NoError(t, s.Host(ctx, m))
			require.False(t, c.Gate.Enter())
			require.Equal(t, "switching", s.Status().Phase)
			require.Contains(t, s.Status().Reason, "Recovery required")
			require.Empty(t, s.Status().LastResult)
			m.Result = result
			if result != "ready" {
				require.ErrorIs(t, s.Host(ctx, m), ErrConflict)
				require.False(t, c.Gate.Enter())
				c.Installed, c.Gate = original, new(dispatch.Gate)
				c.Installed.Commit = strings.Repeat("f", 40)
				s = start(t, c)
				require.ErrorIs(t, s.Host(ctx, m), ErrConflict, "same tag but different build")
				require.False(t, c.Gate.Enter())
				c.Installed, c.Gate = original, new(dispatch.Gate)
				s = start(t, c)
				require.Equal(t, m.Transaction, s.Status().Transaction)
				require.False(t, c.Gate.Enter())
			}
			require.NoError(t, s.Host(ctx, m))
			require.NoError(t, s.Host(ctx, m))
			require.Equal(t, result, s.Status().LastResult)
			require.True(t, c.Gate.Enter())
			c.Gate.Leave()
		})
	}
}

func TestASBClaimSurvivesModeMismatch(t *testing.T) {
	c, m, candidate := claimedASB(t)
	c.Mode, c.Installed, c.Gate = Pinned, candidate, new(dispatch.Gate)
	_, err := New(t.Context(), c)
	require.Error(t, err)
	c.Mode, c.Installed = ASB, Offer{}
	_, err = New(t.Context(), c)
	require.Error(t, err)
	c.Installed = candidate
	s := start(t, c)
	require.Equal(t, m.Transaction, s.Status().Transaction)
	require.False(t, c.Gate.Enter())
	m.Result = "ready"
	require.NoError(t, s.Host(t.Context(), m))
	require.True(t, c.Gate.Enter())
	c.Gate.Leave()
}

func TestASBHostCLIAndCheckFailures(t *testing.T) {
	c, _ := setup(t)
	now := time.Unix(12345, 0)
	c.Mode, c.Installer, c.Now = ASB, nil, func() time.Time { return now }
	s := start(t, c)
	feed := testFeed("v2.0.0")
	send := func(action string, f *Feed) error {
		return s.Host(t.Context(), HostMessage{HostID: c.HostID, Action: action, Feed: f})
	}
	require.NoError(t, send("publish", &feed))
	require.Equal(t, "idle", s.Status().Phase)
	now = now.Add(9 * time.Hour)
	require.Contains(t, s.Status().CheckError, "stale")
	require.NoError(t, send("check-failed", nil))
	require.Contains(t, s.Status().CheckError, "GitHub")
	require.Empty(t, s.Status().Offered)
	require.ErrorIs(t, send("apply", nil), ErrConflict)
	require.NoError(t, send("apply", &feed))
	st := s.Status()
	require.Empty(t, st.CheckError)
	require.False(t, st.Auto)
	require.False(t, st.Automatic)
	require.Equal(t, "pending", st.Phase)
	require.ErrorIs(t, send("apply", &feed), ErrConflict)
	require.ErrorIs(t, send("check-failed", nil), ErrConflict)
	require.NoError(t, s.Host(t.Context(), HostMessage{HostID: c.HostID, Action: "claim", Tag: feed.Tag, Transaction: st.Transaction}))
	require.False(t, c.Gate.Enter())
}

func TestASBAutoWithoutClientAfterRestart(t *testing.T) {
	c, _ := setup(t)
	c.Mode, c.Installer = ASB, nil
	s := start(t, c)
	enabled := true
	require.NoError(t, s.Request(t.Context(), c.HostID, "opt-in", "", &enabled))
	// No device participates after the policy is saved.
	s = start(t, c)
	feed := testFeed("v2.0.0")
	require.NoError(t, s.Host(t.Context(), HostMessage{HostID: c.HostID, Action: "publish", Feed: &feed}))
	s.step(t.Context())
	st := s.Status()
	require.True(t, st.Automatic)
	require.Equal(t, st.Transaction, st.RequestID)
	msg := HostMessage{HostID: c.HostID, Action: "claim", Tag: feed.Tag, Transaction: st.Transaction}
	require.NoError(t, s.Host(t.Context(), msg))
	require.False(t, c.Gate.Enter())
	c.Gate = new(dispatch.Gate)
	c.Installed = st.Offered
	s = start(t, c)
	msg.Action, msg.Result = "result", "ready"
	require.NoError(t, s.Host(t.Context(), msg))
	require.True(t, c.Gate.Enter())
	c.Gate.Leave()
	s.step(t.Context())
	require.Equal(t, "idle", s.Status().Phase)
	require.Equal(t, "ready", s.Status().LastResult)
}
