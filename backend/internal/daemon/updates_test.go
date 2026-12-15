package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd"
	"github.com/aoagents/agent-orchestrator/backend/internal/mobilebridge"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/agentauth"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/daemonupdate"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type updateProbe struct {
	reason     string
	alive, job bool
	err        error
}

func (p *updateProbe) DaemonUpdateBlockers(context.Context) ([]domain.UpdateBlocker, error) {
	if p.reason != "" {
		return []domain.UpdateBlocker{{Kind: "reviewer"}}, nil
	}
	return nil, nil
}
func (p *updateProbe) DaemonUpdateTerminals(context.Context) (map[string]domain.UpdateBlocker, error) {
	return map[string]domain.UpdateBlocker{"review-tty": {ID: "review-tty"}}, nil
}
func (p *updateProbe) DaemonUpdateChatOwners(context.Context) (domain.UpdateOwners, error) {
	return nil, nil
}
func (p *updateProbe) IsChildAlive(context.Context, ports.RuntimeHandle) (bool, error) {
	return p.alive, p.err
}
func (p *updateProbe) ActiveLogins() []domain.UpdateBlocker { return nil }
func (p *updateProbe) ActiveJobs() []domain.UpdateBlocker {
	if p.job {
		return []domain.UpdateBlocker{{Kind: "runtime-install"}}
	}
	return nil
}
func (p *updateProbe) UpdateIdle(context.Context, domain.UpdateOwners) []domain.UpdateBlocker {
	return nil
}

func TestDaemonUpdateFailClosed(t *testing.T) {
	p := &updateProbe{}
	a := updateActivity{store: p, chat: p, jobs: p, runtime: p, auth: p}
	check := func(want string) { t.Helper(); require.Equal(t, want, domain.UpdateReason(a.blockers(t.Context()))) }
	check("Startup reconciliation incomplete")
	a.reconciled.Store(true)
	p.reason = "Review in progress"
	check(p.reason)
	p.reason = ""
	p.job = true
	check("Install job in progress")
	p.job = false
	p.err = errors.New("transport lost")
	check("Terminal activity unknown")
	p.job = true
	p.reason = "Review in progress"
	rows := a.blockers(t.Context())
	require.Len(t, rows, 3)
	require.Equal(t, "reviewer", rows[0].Kind)
	require.Equal(t, "runtime-install", rows[1].Kind)
	require.Equal(t, "probe-error", rows[2].Probe)
	require.NotContains(t, fmt.Sprint(rows), "transport lost")
	p.job, p.reason = false, ""
	p.err = nil
	p.alive = true
	check("Live terminal or command")
	p.alive = false
	check("")
}

type loginExecutable string

func (e loginExecutable) LookPath(string) (string, error) { return string(e), nil }

func TestDaemonUpdateWaitsForBackgroundLogin(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux daemon")
	}
	path := filepath.Join(t.TempDir(), "codex")
	require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\nexec /bin/sleep 60\n"), 0700))
	auth := agentauth.New(loginExecutable(path), nil)
	t.Cleanup(auth.Close)
	gate := new(dispatch.Gate)
	router := httpd.NewRouterWithControl(config.Config{}, nil, nil, httpd.APIDeps{AgentAuth: auth, DispatchGate: gate}, httpd.ControlDeps{})
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/v1/agents/codex/auth/operations", strings.NewReader(`{"method":"device_code"}`))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusAccepted, w.Code, w.Body.String())
	require.True(t, gate.Pause(), "request has returned")
	defer gate.Resume()
	p := &updateProbe{}
	a := updateActivity{store: p, jobs: p, runtime: p, chat: p, auth: auth}
	a.reconciled.Store(true)
	require.Equal(t, "Sign-in in progress", domain.UpdateReason(a.blockers(t.Context())))
	var login agentauth.LoginSnapshot
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &login))
	_, err := auth.CancelLogin(t.Context(), "codex", login.ID)
	require.NoError(t, err)
	require.Empty(t, domain.UpdateReason(a.blockers(t.Context())))
}

func TestDaemonUpdateStartupRequiresClaimedIdentity(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	store := sqlitetest.MustOpenAt(t, dir)
	startup := func() (mobilebridge.Identity, error) {
		return startupIdentity(ctx, store, dir, slog.Default())
	}
	original, err := startup()
	require.NoError(t, err)
	require.NotEmpty(t, original.HostID)
	path := mobilebridge.IdentityPath(dir)
	identity, err := os.ReadFile(path)
	require.NoError(t, err)
	st := daemonupdate.State{Mode: daemonupdate.ASB, Phase: "switching", Transaction: uuid.NewString()}
	data, err := json.Marshal(st)
	require.NoError(t, err)
	require.NoError(t, store.SaveDaemonUpdate(ctx, original.HostID, string(data), "", ""))
	require.NoError(t, os.Remove(path))
	_, err = startup()
	require.Error(t, err, "missing identity must not bypass a saved switch")
	require.NoFileExists(t, path)
	for _, invalid := range []string{"{", `{"hostId":"other"}`} {
		require.NoError(t, os.WriteFile(path, []byte(invalid), 0600))
		_, err = startup()
		require.Error(t, err)
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, invalid, string(got))
	}
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.Mkdir(path, 0700))
	_, err = startup()
	require.Error(t, err, "unreadable identity must not bypass a saved switch")
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.WriteFile(path, identity, 0600))
	restored, err := startup()
	require.NoError(t, err)
	require.Equal(t, original, restored)
	gate := new(dispatch.Gate)
	s, err := daemonupdate.New(ctx, daemonupdate.Config{HostID: restored.HostID, Mode: daemonupdate.ASB, Installed: daemonupdate.Offer{Tag: "v1.1.0"}, Store: store, Gate: gate})
	require.NoError(t, err)
	require.Equal(t, st.Transaction, s.Status().Transaction)
	require.False(t, gate.Enter())

	require.NoError(t, store.SaveDaemonUpdate(ctx, "other", string(data), "", ""))
	_, err = startup()
	require.Error(t, err, "two outstanding claims cannot both own this data directory")
}

func TestDaemonUpdateStartupFallbackWithoutSwitch(t *testing.T) {
	dir := t.TempDir()
	store := sqlitetest.MustOpenAt(t, dir)
	require.NoError(t, store.SaveDaemonUpdate(t.Context(), "other", `{"Phase":"idle"}`, "", ""))
	require.NoError(t, os.MkdirAll(mobilebridge.IdentityPath(dir), 0700))
	id, err := startupIdentity(t.Context(), store, dir, slog.Default())
	require.NoError(t, err)
	require.Empty(t, id.HostID)
}

func TestDaemonUpdateMixedFindingsAndExitedReview(t *testing.T) {
	ctx := t.Context()
	_, st, chat, worker := stoppedReviewFixture(t, t.TempDir())
	now := time.Now()
	review := domain.Review{ID: "saved-review", SessionID: worker.ID, ProjectID: worker.ProjectID, Harness: domain.ReviewerDeepSeek,
		InterfaceMode: domain.ReviewerInterfaceChat, ReviewerActivityState: domain.ActivityIdle, ProviderConversationID: "private-native-id",
		CreatedAt: now, UpdatedAt: now}
	require.NoError(t, st.UpsertReview(ctx, review))
	worker.Activity.State = domain.ActivityActive
	require.NoError(t, st.UpdateSession(ctx, worker))
	p := &updateProbe{job: true}
	a := updateActivity{store: st, jobs: p, auth: p, runtime: p, chat: chat}
	a.reconciled.Store(true)
	rows := a.blockers(ctx)
	require.Equal(t, "Agent turn active or pending", domain.UpdateReason(rows))
	require.Len(t, rows, 4)
	require.Equal(t, "runtime-install", rows[1].Kind)
	worker, _, err := st.GetSession(ctx, worker.ID)
	require.NoError(t, err)
	worker.Activity.State = domain.ActivityExited
	require.NoError(t, st.UpdateSession(ctx, worker))
	p.job = false
	rows = a.blockers(ctx)
	require.Len(t, rows, 1)
	b := rows[0]
	require.Equal(t, "missing-owner", b.Probe)
	require.Equal(t, "idle", b.ReviewerState)
	require.Equal(t, "saved-review", b.ReviewID)
	require.Equal(t, string(worker.ID), b.SessionID)
	require.Equal(t, string(review.Harness), b.Harness)
	require.NotContains(t, fmt.Sprint(b), "private-native-id")
	review.ReviewerActivityState = domain.ActivityExited
	require.NoError(t, st.UpsertReview(ctx, review))
	require.Empty(t, a.blockers(ctx))
}
