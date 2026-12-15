package daemonupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

type fakeInstaller struct {
	offer                           Offer
	checks, stages, submits, cleans int
	stage, check                    func()
	checkErr                        error
	failure, stageErr               error
	result                          string
}

func (f *fakeInstaller) Check(context.Context) (Offer, error) {
	f.checks++
	if f.check != nil {
		f.check()
	}
	return f.offer, f.checkErr
}
func (f *fakeInstaller) Stage(context.Context, Offer, string) error {
	f.stages++
	if f.stage != nil {
		f.stage()
	}
	return f.stageErr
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
	return Config{HostID: "host", Mode: Bare, Installed: Offer{Tag: "v1.9.0"}, Store: sqlitetest.MustOpen(t), Gate: new(dispatch.Gate), Blockers: func(context.Context, func(domain.UpdateBlocker)) {}, Installer: f}, f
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
	now = now.Add(30*time.Minute - time.Second)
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
	c.Blockers = func(_ context.Context, report func(domain.UpdateBlocker)) {
		if busy != "" {
			report(domain.UpdateBlocker{Kind: "task-agent"})
		}
	}
	s := start(t, c)
	apply := func(host, id, tag string) error { return s.Request(ctx, host, id, tag, nil) }
	require.ErrorIs(t, apply("other", "1", f.offer.Tag), ErrConflict)
	require.ErrorIs(t, apply("host", "1", "v1.0.1"), ErrConflict)
	require.ErrorIs(t, apply("host", "", f.offer.Tag), ErrInvalid)
	require.NoError(t, apply("host", "1", f.offer.Tag))
	require.NoError(t, apply("host", "1", f.offer.Tag))
	require.ErrorIs(t, apply("host", "1", "v1.0.2"), ErrConflict)
	require.ErrorIs(t, apply("host", "2", f.offer.Tag), ErrConflict)
	f.stage = func() { busy = "Task agent active or waiting" }
	s.step(ctx)
	require.Equal(t, busy, s.Status().Reason)
	require.True(t, c.Gate.Enter(), "unsafe attempt must release the fence")
	s.Inspect(ctx)
	require.Len(t, s.Status().Observation.Blockers, 2)
	require.Equal(t, "dispatch", s.Status().Observation.Blockers[0].Kind)
	require.Equal(t, "task-agent", s.Status().Observation.Blockers[1].Kind)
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
	blocked := "Terminal activity unknown"
	c.Blockers = func(_ context.Context, report func(domain.UpdateBlocker)) {
		if blocked != "" {
			report(domain.UpdateBlocker{Kind: "terminal-unknown"})
		}
	}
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

func TestCheckNowCoalescesAndPreservesSuccess(t *testing.T) {
	c, f := setup(t)
	ctx := t.Context()
	now := time.Unix(12345, 0)
	c.Now = func() time.Time { return now }
	s := start(t, c)
	first := s.Status().CheckedAt
	now = now.Add(time.Minute)
	require.ErrorIs(t, s.CheckNow(ctx, "another", "check"), ErrConflict)
	require.ErrorIs(t, s.CheckNow(ctx, c.HostID, ""), ErrInvalid)
	require.NoError(t, s.CheckNow(ctx, c.HostID, "check"))
	require.NoError(t, s.CheckNow(ctx, c.HostID, "also"))
	f.check = func() {
		require.True(t, s.Status().Checking)
		require.NoError(t, s.CheckNow(ctx, c.HostID, "while-checking"))
	}
	f.checkErr = errors.New("private diagnostics")
	s.step(ctx)
	f.check = nil
	st := s.Status()
	require.Equal(t, first, st.CheckedAt)
	require.Equal(t, now.Add(15*time.Minute).UnixMilli(), st.NextCheckAt())
	require.Contains(t, st.CheckError, "GitHub")
	require.NotContains(t, st.CheckError, "private")
	require.False(t, st.CheckQueued || st.Checking || st.Auto)
	require.Empty(t, st.Transaction)
	require.NoError(t, s.CheckNow(ctx, c.HostID, "check"))
	require.ErrorIs(t, s.Request(ctx, c.HostID, "check", f.offer.Tag, nil), ErrConflict)
	now = now.Add(15*time.Minute - time.Millisecond)
	s = start(t, c)
	require.Equal(t, 2, f.checks)
	require.Equal(t, first, s.Status().CheckedAt)
	now = now.Add(time.Millisecond)
	s.step(ctx)
	require.Equal(t, 3, f.checks)
	f.checkErr = nil
	f.offer.Tag = "v2.0.0"
	require.NoError(t, s.CheckNow(ctx, c.HostID, "recover"))
	s = start(t, c)
	st = s.Status()
	require.Equal(t, 4, f.checks)
	require.Equal(t, f.offer, st.Offered)
	require.Equal(t, now.UnixMilli(), st.CheckedAt)
	require.Equal(t, now.Add(30*time.Minute).UnixMilli(), st.NextCheckAt())
	require.Empty(t, st.CheckError)
	require.Zero(t, f.stages+f.submits)
	require.NoError(t, s.Request(ctx, c.HostID, "install", f.offer.Tag, nil))
	require.ErrorIs(t, s.CheckNow(ctx, c.HostID, "busy"), ErrConflict)
	c.HostID, c.Mode = "other", Pinned
	other := start(t, c)
	require.ErrorIs(t, other.CheckNow(ctx, c.HostID, "check"), ErrConflict)
	require.Zero(t, other.Status().NextCheckAt())
}

func TestASBQueuedCheckFailureAndRecovery(t *testing.T) {
	c, f := setup(t)
	now := time.Unix(12345, 0)
	c.Mode, c.Now = ASB, func() time.Time { return now }
	ctx := t.Context()
	s := start(t, c)
	feed := testFeed(f.offer.Tag)
	publish := HostMessage{HostID: c.HostID, Action: "publish", Feed: &feed}
	require.NoError(t, s.Host(ctx, publish))
	first := s.Status().CheckedAt
	now = now.Add(time.Minute)
	require.NoError(t, s.CheckNow(ctx, c.HostID, "force"))
	s = start(t, c)
	require.True(t, s.Status().CheckQueued)
	require.NoError(t, s.Host(ctx, HostMessage{HostID: c.HostID, Action: "check-failed"}))
	st := s.Status()
	require.False(t, st.CheckQueued)
	require.Equal(t, first, st.CheckedAt)
	require.Equal(t, now.Add(15*time.Minute).UnixMilli(), st.NextCheckAt())
	require.NoError(t, s.CheckNow(ctx, c.HostID, "retry"))
	require.NoError(t, s.Host(ctx, publish))
	s.step(ctx)
	st = s.Status()
	require.False(t, st.CheckQueued || st.Auto || st.pending())
	require.Equal(t, now.UnixMilli(), st.CheckedAt)
	require.Empty(t, st.CheckError)
	require.Zero(t, f.checks+f.stages+f.submits)
}

func TestLegacyFailureIsNotASuccess(t *testing.T) {
	c, f := setup(t)
	now := time.Unix(12345, 0)
	c.Now = func() time.Time { return now }
	legacy := fmt.Sprintf(`{"Mode":"systemd","Current":"v1.9.0","CheckError":"Release check failed","CheckedAt":%d}`, now.UnixMilli())
	require.NoError(t, c.Store.SaveDaemonUpdate(t.Context(), c.HostID, legacy, "", ""))
	s := start(t, c)
	require.Zero(t, s.Status().CheckedAt)
	require.Equal(t, now.Add(15*time.Minute).UnixMilli(), s.Status().NextCheckAt())
	require.Zero(t, f.checks)
	now = now.Add(15 * time.Minute)
	s.step(t.Context())
	require.Equal(t, 1, f.checks)
	require.Equal(t, now.UnixMilli(), s.Status().CheckedAt)
}

func TestCheckNowWakesRunningDaemon(t *testing.T) {
	c, f := setup(t)
	s := start(t, c)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{})
	f.check = func() {
		close(started)
		<-ctx.Done()
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Run(ctx)
	}()
	require.NoError(t, s.CheckNow(ctx, c.HostID, "wake"))
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("queued lookup did not wake the daemon")
	}
	require.True(t, s.Status().Checking)
	require.NoError(t, s.CheckNow(ctx, c.HostID, "concurrent"))
	cancel()
	<-done
	require.Equal(t, 2, f.checks)
	require.Zero(t, f.stages+f.submits)
}

func TestWaitingRequestObservationsAndRetry(t *testing.T) {
	ctx := t.Context()
	c, f := setup(t)
	now := time.Date(2026, 12, 15, 9, 39, 56, 0, time.FixedZone("Brisbane", 10*60*60))
	c.Now = func() time.Time { return now }
	kind := "reviewer"
	var probes int
	c.Blockers = func(_ context.Context, report func(domain.UpdateBlocker)) {
		probes++
		if kind != "" {
			report(domain.UpdateBlocker{Kind: kind})
		}
	}
	s := start(t, c)
	discovery := now.UnixMilli()
	now = now.Add(time.Hour)
	since := now.UnixMilli()
	require.NoError(t, s.Request(ctx, "host", "manual", f.offer.Tag, nil))
	for _, reason := range []string{"reviewer", "reviewer", "coordination"} {
		kind = reason
		now = now.Add(time.Minute)
		s.step(ctx)
		st := s.Status()
		require.Equal(t, now.UnixMilli(), st.DecisionAt)
		require.Equal(t, since, st.WaitingSince)
		require.Equal(t, now.Add(time.Minute).UnixMilli(), st.NextIdleRetryAt())
		require.Equal(t, discovery, st.CheckedAt)
		require.Equal(t, kind, st.Observation.Blockers[0].Kind)
	}
	decision := now.UnixMilli()
	s, err := New(ctx, c)
	require.NoError(t, err)
	require.Equal(t, since, s.Status().WaitingSince)
	require.Equal(t, decision, s.Status().DecisionAt)
	kind = "session"
	now = now.Add(time.Second)
	s.Inspect(ctx)
	st := s.Status()
	require.Equal(t, "Job in progress", st.Reason)
	require.Equal(t, decision, st.DecisionAt)
	require.Equal(t, now.UnixMilli(), st.Observation.IdleCheckedAt)
	require.Equal(t, "session", st.Observation.Blockers[0].Kind)
	kind = ""
	s.Inspect(ctx)
	require.Empty(t, s.Status().Observation.Blockers)
	require.Equal(t, 1, f.checks)
	require.Zero(t, f.stages)
	before := probes
	s.step(ctx)
	require.Equal(t, before+2, probes)
	require.Equal(t, 1, f.submits)
	c.Installed, c.Gate, f.result = f.offer, new(dispatch.Gate), "ready"
	s = start(t, c)
	require.Equal(t, "ready", s.Status().LastResult)
	require.Zero(t, s.Status().WaitingSince)
	require.Nil(t, s.Status().Observation)
}

func TestOverlappingInspectionsPublishInProbeOrder(t *testing.T) {
	c, f := setup(t)
	synctest.Test(t, func(t *testing.T) {
		first, second := make(chan struct{}), make(chan struct{})
		var calls int
		c.Blockers = func(_ context.Context, report func(domain.UpdateBlocker)) {
			calls++
			switch calls {
			case 1:
				report(domain.UpdateBlocker{Kind: "reviewer"})
			case 2:
				<-first
				report(domain.UpdateBlocker{Kind: "turn"})
			default:
				<-second
			}
		}
		ctx := t.Context()
		s := start(t, c)
		require.NoError(t, s.Request(ctx, "host", "manual", f.offer.Tag, nil))
		s.step(ctx)
		decision := s.Status()
		require.Equal(t, "deferred", decision.Phase)
		go s.Inspect(ctx)
		synctest.Wait()
		go s.Inspect(ctx)
		synctest.Wait() // Both captured the same decision before the first probe finished.
		close(first)
		synctest.Wait()
		require.Equal(t, "turn", s.Status().Observation.Blockers[0].Kind)
		close(second)
		synctest.Wait()
		got := s.Status()
		require.Equal(t, 3, calls)
		require.Empty(t, got.Observation.Blockers)
		require.Equal(t, decision.Reason, got.Reason)
		require.Equal(t, decision.DecisionAt, got.DecisionAt)
		require.Equal(t, decision.Phase, got.Phase)
		require.Zero(t, f.stages)
	})
}

func TestASBClaimWaitsForInspectionBeforePausing(t *testing.T) {
	c, f := setup(t)
	c.Mode = ASB
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var calls int
		c.Blockers = func(_ context.Context, report func(domain.UpdateBlocker)) {
			calls++
			if calls == 1 {
				<-release
			} else if c.Gate.Enter() {
				c.Gate.Leave()
				t.Error("final idle check ran with dispatch open")
			}
		}
		ctx := t.Context()
		s := start(t, c)
		feed := testFeed(f.offer.Tag)
		require.NoError(t, s.Host(ctx, HostMessage{HostID: "host", Action: "apply", Feed: &feed}))
		msg := HostMessage{HostID: "host", Action: "claim", Transaction: s.Status().Transaction, Tag: feed.Tag}
		go s.Inspect(ctx)
		synctest.Wait()
		done := make(chan error, 1)
		go func() { done <- s.Host(ctx, msg) }()
		synctest.Wait()
		if c.Gate.Enter() {
			c.Gate.Leave()
		} else {
			t.Error("claim paused dispatch while waiting for inspection")
		}
		close(release)
		require.NoError(t, <-done)
		require.Equal(t, 2, calls)
		require.Equal(t, "switching", s.Status().Phase)
		require.False(t, c.Gate.Enter())
	})
}

func TestASBProbeQueueTimeoutCannotAuthorizeSwitch(t *testing.T) {
	c, f := setup(t)
	c.Mode = ASB
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		s := start(t, c)
		feed := testFeed(f.offer.Tag)
		require.NoError(t, s.Host(ctx, HostMessage{HostID: "host", Action: "apply", Feed: &feed}))
		s.Inspect(ctx)
		previous := s.Status().Observation
		require.NotNil(t, previous)
		s.probing <- struct{}{} // Hold the slot beyond both deadlines.
		s.Inspect(ctx)
		require.Same(t, previous, s.Status().Observation)
		msg := HostMessage{HostID: "host", Action: "claim", Transaction: s.Status().Transaction, Tag: feed.Tag}
		require.ErrorIs(t, s.Host(ctx, msg), ErrConflict)
		<-s.probing
		require.Equal(t, "Activity unknown", s.Status().Reason)
		require.True(t, c.Gate.Enter())
		c.Gate.Leave()
		require.NoError(t, s.Host(ctx, msg))
		require.False(t, c.Gate.Enter())
	})
}

func TestForceEscalatesOnceAndPreservesPolicy(t *testing.T) {
	for _, auto := range []bool{false, true} {
		t.Run(fmt.Sprintf("auto=%t", auto), func(t *testing.T) {
			ctx := t.Context()
			c, f := setup(t)
			var probes int
			c.Blockers = func(_ context.Context, report func(domain.UpdateBlocker)) {
				probes++
				report(domain.UpdateBlocker{Kind: "terminal-live"})
				report(domain.UpdateBlocker{Kind: "turn"})
				report(domain.UpdateBlocker{Kind: "unknown"})
			}
			s := start(t, c)
			tag := f.offer.Tag
			idle := s.Status().ForceToken
			if auto {
				require.NoError(t, s.Request(ctx, "host", "policy", tag, &auto))
			} else {
				require.NoError(t, s.Request(ctx, "host", "apply", tag, nil))
			}
			s.step(ctx)
			before := s.Status()
			require.Equal(t, "deferred", before.Phase)
			require.Equal(t, auto, before.Automatic)
			require.NotEmpty(t, before.ForceToken)
			require.NotEqual(t, idle, before.ForceToken)
			require.ErrorIs(t, s.Force(ctx, "host", "x", tag, idle), ErrConflict)
			require.ErrorIs(t, s.Force(ctx, "other", "x", tag, before.ForceToken), ErrConflict)
			require.ErrorIs(t, s.Force(ctx, "host", "x", "v2.0.0", before.ForceToken), ErrConflict)
			require.ErrorIs(t, s.Force(ctx, "host", before.RequestID, tag, before.ForceToken), ErrConflict)
			require.ErrorIs(t, s.Force(ctx, "host", "x", tag, ""), ErrInvalid)
			force := func(id string) error { return s.Force(ctx, "host", id, tag, before.ForceToken) }
			replies := make(chan error, 2)
			for _, id := range []string{"clientA", "clientB"} {
				go func() { replies <- force(id) }()
			}
			require.ElementsMatch(t, []error{nil, ErrConflict}, []error{<-replies, <-replies})
			confirmed := s.Status()
			require.True(t, confirmed.Forced)
			require.Equal(t, auto, confirmed.Auto)
			require.False(t, confirmed.Automatic)
			require.Equal(t, before.Transaction, confirmed.Transaction)
			require.Equal(t, before.WaitingSince, confirmed.WaitingSince)
			require.Empty(t, confirmed.ForceToken)
			require.Empty(t, confirmed.Reason)
			require.Nil(t, confirmed.Observation)
			s.Inspect(ctx)
			c.Gate = new(dispatch.Gate)
			var err error
			s, err = New(ctx, c)
			require.NoError(t, err)
			require.NoError(t, force(confirmed.RequestID))
			require.ErrorIs(t, s.Request(ctx, "host", confirmed.RequestID, tag, nil), ErrConflict)
			require.True(t, c.Gate.Enter())
			f.failure = errors.New("lost worker reply")
			s.step(ctx)
			require.Equal(t, 1, probes)
			require.Equal(t, 1, f.stages)
			require.Equal(t, 1, f.submits)
			require.Equal(t, "switching", s.Status().Phase)
			require.False(t, c.Gate.Enter())
			c.Gate.Leave()
			require.NoError(t, force(confirmed.RequestID))
			require.ErrorIs(t, force("second"), ErrConflict)
			f.result = "recovery-required"
			s.step(ctx)
			require.False(t, c.Gate.Enter())
			f.result = "rolled-back"
			s.step(ctx)
			require.True(t, c.Gate.Enter())
			c.Gate.Leave()
			require.NoError(t, force(confirmed.RequestID))
			require.ErrorIs(t, force("stale"), ErrConflict)
			s.step(ctx)
			require.Equal(t, "rolled-back", s.Status().LastResult)
			require.False(t, s.Status().Forced)
			require.Equal(t, auto, s.Status().Auto)
			require.Equal(t, 1, f.submits)
		})
	}
}

func TestForceAvailableOfferStillRequiresVerification(t *testing.T) {
	ctx := t.Context()
	c, f := setup(t)
	c.Blockers = nil
	s := start(t, c)
	token := s.Status().ForceToken
	f.stageErr = ErrConflict
	require.NoError(t, s.Force(ctx, "host", "decision", f.offer.Tag, token))
	s.step(ctx)
	st := s.Status()
	require.Equal(t, "verification-failed", st.LastResult)
	require.Contains(t, st.LastFailure, "release changed")
	require.NotEqual(t, token, st.ForceToken)
	require.False(t, st.Forced)
	require.NoError(t, s.Force(ctx, "host", "decision", f.offer.Tag, token))
	require.ErrorIs(t, s.Force(ctx, "host", "new", f.offer.Tag, token), ErrConflict)
	require.NoError(t, s.Request(ctx, "host", "ordinary", f.offer.Tag, nil))
	s.step(ctx)
	require.Equal(t, "Activity unknown", s.Status().Reason)
	require.Equal(t, 1, f.stages)
	require.Zero(t, f.submits)
}

func TestForceDuringFirstActivityProbe(t *testing.T) {
	ctx := t.Context()
	c, f := setup(t)
	var s *Service
	c.Blockers = func(_ context.Context, report func(domain.UpdateBlocker)) {
		require.NoError(t, s.Force(ctx, "host", "override", f.offer.Tag, s.Status().ForceToken))
		report(domain.UpdateBlocker{Kind: "terminal-unknown"})
	}
	s = start(t, c)
	require.NoError(t, s.Request(ctx, "host", "ordinary", f.offer.Tag, nil))
	s.step(ctx)
	require.True(t, s.Status().Forced)
	require.Equal(t, 1, f.submits)
	require.False(t, c.Gate.Enter())
}

func TestForceBindsSameTagSelectionAndReportsASBFailure(t *testing.T) {
	ctx := t.Context()
	c, f := setup(t)
	c.Mode, c.Installer = ASB, nil
	s := start(t, c)
	feed := testFeed(f.offer.Tag)
	publish := HostMessage{HostID: c.HostID, Action: "publish", Feed: &feed}
	require.NoError(t, s.Host(ctx, publish))
	stale := s.Status().ForceToken
	feed.Targets[0].SHA256 = strings.Repeat("d", 64)
	require.NoError(t, s.Host(ctx, publish))
	require.ErrorIs(t, s.Force(ctx, c.HostID, "old", feed.Tag, stale), ErrConflict)
	token := s.Status().ForceToken
	require.NoError(t, s.Force(ctx, c.HostID, "fresh", feed.Tag, token))
	msg := HostMessage{HostID: c.HostID, Action: "result", Tag: feed.Tag, Transaction: s.Status().Transaction, Result: "failed", Failure: "raw host message"}
	require.ErrorIs(t, s.Host(ctx, msg), ErrInvalid)
	require.True(t, s.Status().Forced)
	msg.Failure = "selection"
	require.NoError(t, s.Host(ctx, msg))
	require.NoError(t, s.Host(ctx, msg))
	require.Contains(t, s.Status().LastFailure, "Check for updates again")
	require.False(t, s.Status().Forced)
	require.NoError(t, s.Force(ctx, c.HostID, "fresh", feed.Tag, token))
	require.Equal(t, "idle", s.Status().Phase)
}

type failFirstResultStore struct {
	Store
	writes int
}

func (s *failFirstResultStore) SaveDaemonUpdate(ctx context.Context, host, raw, id, fp string) error {
	var st State
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return err
	}
	if st.LastResult != "" {
		s.writes++
		if s.writes == 1 {
			return errors.New("disk full")
		}
	}
	return s.Store.SaveDaemonUpdate(ctx, host, raw, id, fp)
}

func TestRetryPreparationFailureAfterStoreRecovers(t *testing.T) {
	for _, force := range []bool{false, true} {
		t.Run(fmt.Sprintf("force=%t", force), func(t *testing.T) {
			ctx := t.Context()
			c, f := setup(t)
			store := &failFirstResultStore{Store: c.Store}
			c.Store = store
			s := start(t, c)
			if force {
				require.NoError(t, s.Force(ctx, c.HostID, "forced", f.offer.Tag, s.Status().ForceToken))
			} else {
				require.NoError(t, s.Request(ctx, c.HostID, "manual", f.offer.Tag, nil))
			}
			tx := s.Status().Transaction
			f.stageErr = ErrConflict
			s.step(ctx)
			require.Equal(t, 1, store.writes)
			require.Equal(t, 1, f.cleans, "free staging space even if the result write fails")
			require.Equal(t, "preparing", s.Status().Phase)
			f.stageErr = nil // A repeated stage would now succeed and install.
			s.step(ctx)
			require.Equal(t, 2, store.writes)
			require.Equal(t, "idle", s.Status().Phase)
			require.Equal(t, 1, f.cleans)
			require.Equal(t, 1, f.stages)
			require.Zero(t, f.submits)
			restarted, err := New(ctx, c)
			require.NoError(t, err)
			st := restarted.Status()
			require.Equal(t, tx, st.Transaction)
			require.Equal(t, "verification-failed", st.LastResult)
			require.Equal(t, stageFailure(ErrConflict), st.LastFailure)
			require.False(t, st.Forced)
			require.NoError(t, restarted.Request(ctx, c.HostID, "later", f.offer.Tag, nil))
		})
	}
}
