package httpd

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/mobilebridge"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/daemonupdate"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestDaemonUpdatePairedDeviceAndLocalBoundaries(t *testing.T) {
	gate := new(dispatch.Gate)
	svc, err := daemonupdate.New(t.Context(), daemonupdate.Config{HostID: "host", Mode: daemonupdate.ASB, Installed: daemonupdate.Offer{Tag: "v1.0.0"}, Store: sqlitetest.MustOpen(t), Gate: gate})
	require.NoError(t, err)
	router := NewRouterWithControl(config.Config{}, nil, nil, APIDeps{HostID: "host", DaemonUpdate: svc, DispatchGate: gate}, ControlDeps{RequestShutdown: func() { t.Error("shutdown called") }})
	lan := NewMobileLAN(router, "host", 0, nil)
	devices, err := mobilebridge.LoadAccessDevices(mobilebridge.AccessDevicesPath(t.TempDir()))
	require.NoError(t, err)
	device, token, err := devices.Issue("desktop", "linux", time.Now())
	require.NoError(t, err)
	lan.UseDeviceCredentials(devices, nil)
	lan.SetPasswordHash(mobilebridge.HashPassword("shared"))
	const path = "/api/v1/daemon-update"
	const internal = "/internal/daemon-update"
	const policy = `{"hostId":"host","requestId":"r","action":"enable-auto","offeredTag":""}`
	const poll = `{"hostId":"host","action":"poll"}`
	check := func(h http.Handler, url, bearer, body, origin, host string, want int) {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, "http://127.0.0.1"+url, strings.NewReader(body))
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		req.Header.Set("X-AO-Expected-Host-ID", host)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		require.Equal(t, want, w.Code, "%s: %s", url, w.Body.String())
	}
	check(router, path, token, policy, "", "host", 403)
	check(lan.handler, path, "", "", "", "host", 401)
	check(lan.handler, path, "shared", policy, "", "host", 403)
	check(lan.handler, path, token, policy, "http://localhost", "host", 403)
	check(lan.handler, path, token, policy, "", "other", 421)
	check(lan.handler, path, token, strings.Replace(policy, "host\"", "other\"", 1), "", "host", 400)
	check(lan.handler, path, token, strings.Replace(policy, "}", `,"url":"https://invalid"}`, 1), "", "host", 400)
	check(lan.handler, path, token, policy+"{}", "", "host", 400)
	check(lan.handler, internal, token, poll, "", "host", 404)
	check(lan.handler, "/shutdown", token, "{}", "", "host", 404)
	check(router, internal, "", poll, "https://invalid", "host", 403)
	check(router, internal, "", poll, "", "host", 200)
	const discover = `{"hostId":"host","requestId":"fresh","action":"check","offeredTag":""}`
	check(router, path, token, discover, "", "host", 403)
	check(lan.handler, path, "shared", discover, "", "host", 403)
	check(lan.handler, path, token, discover, "", "other", 421)
	check(lan.handler, path, token, strings.Replace(discover, `"offeredTag":""`, `"offeredTag":"v1.2.0"`, 1), "", "host", 400)
	require.False(t, svc.Status().CheckQueued)
	check(lan.handler, path, token, discover, "", "host", 200)
	require.True(t, svc.Status().CheckQueued)
	require.False(t, svc.Status().Auto)
	check(lan.handler, path, token, "", "", "host", 200)
	check(lan.handler, path, token, policy, "", "host", 200)
	check(lan.handler, path, token, policy, "", "host", 200)
	require.True(t, svc.Status().Auto)
	check(lan.handler, path, token, strings.Replace(policy, "enable-auto", "disable-auto", 1), "", "host", 409)
	const force = `{"hostId":"host","action":"force","offeredTag":"v2.0.0","requestId":"force","forceToken":"stale"}`
	check(router, path, token, force, "", "host", 403)
	check(lan.handler, path, "shared", force, "", "host", 403)
	check(lan.handler, path, token, force, "", "other", 421)
	check(lan.handler, path, token, force, "", "host", 409)
	check(lan.handler, path, token, strings.Replace(force, "forceToken", "unexpected", 1), "", "host", 400)
	require.True(t, gate.Pause())
	check(lan.handler, "/api/v1/sessions", token, "{}", "", "host", 503)
	check(lan.handler, path, token, "", "", "host", 200)
	gate.Resume()
	_, _, err = devices.Revoke(device.ID)
	require.NoError(t, err)
	check(lan.handler, path, token, policy, "", "host", 401)
}

func TestPairedASBManualUpdateRetainsDevice(t *testing.T) {
	pairedASBUpdate(t, false)
}

func TestPairedASBForceRetainsDevice(t *testing.T) {
	pairedASBUpdate(t, true)
}

func pairedASBUpdate(t *testing.T, force bool) {
	ctx := t.Context()
	devices, err := mobilebridge.LoadAccessDevices(mobilebridge.AccessDevicesPath(t.TempDir()))
	require.NoError(t, err)
	_, token, err := devices.Issue("desktop", "linux", time.Now())
	require.NoError(t, err)
	var rows []domain.UpdateBlocker
	cfg := daemonupdate.Config{HostID: "host", Mode: daemonupdate.ASB, Installed: daemonupdate.Offer{Tag: "v1.0.0"}, Store: sqlitetest.MustOpen(t), Blockers: func(_ context.Context, report func(domain.UpdateBlocker)) {
		for _, row := range rows {
			report(row)
		}
	}}
	var primary, paired http.Handler
	restart := func() {
		cfg.Gate = new(dispatch.Gate)
		svc, err := daemonupdate.New(ctx, cfg)
		require.NoError(t, err)
		primary = NewRouterWithControl(config.Config{}, nil, nil, APIDeps{HostID: "host", DaemonUpdate: svc, DispatchGate: cfg.Gate}, ControlDeps{})
		lan := NewMobileLAN(primary, "host", 0, nil)
		lan.UseDeviceCredentials(devices, nil)
		paired = lan.handler
	}
	restart()
	post := func(local bool, body any) map[string]any {
		t.Helper()
		data, err := json.Marshal(body)
		require.NoError(t, err)
		router, path := primary, "/internal/daemon-update"
		if !local {
			router, path = paired, "/api/v1/daemon-update"
		}
		req := httptest.NewRequest("POST", "http://127.0.0.1"+path, bytes.NewReader(data))
		if !local {
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("X-AO-Expected-Host-ID", "host")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, 200, w.Code, w.Body.String())
		var reply map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
		return reply
	}
	tag := "v2.0.0"
	feed := daemonupdate.Feed{FormatVersion: 1, Publisher: "nathanw-io/agent-orchestrator", Component: "daemon", Tag: tag, Version: "2.0.0", Channel: "stable", SourceCommit: strings.Repeat("a", 40), SchemaCompatibility: "ao-sqlite-" + strings.Repeat("b", 40), ReleaseNotes: "Changes", Targets: []daemonupdate.Target{{Target: "daemon-linux-x64", Archive: "ao-daemon-v2.0.0-linux-x64.tar.gz", Size: 42, SHA256: strings.Repeat("c", 64)}}}
	feed.APICompatibility.Min, feed.APICompatibility.Max = 1, 1
	check := map[string]string{"action": "check", "hostId": "host", "requestId": "lookup", "offeredTag": ""}
	require.Equal(t, "queued", post(false, check)["checkState"])
	restart()
	require.Equal(t, "queued", post(true, daemonupdate.HostMessage{Action: "poll", HostID: "host"})["checkState"])
	published := post(true, daemonupdate.HostMessage{Action: "publish", HostID: "host", Feed: &feed})
	require.Equal(t, "idle", published["checkState"])
	require.Equal(t, float64(1800000), published["nextCheckAt"].(float64)-published["checkedAt"].(float64))
	require.Equal(t, "idle", post(false, check)["phase"])
	require.Equal(t, "idle", post(false, check)["checkState"])
	request := map[string]string{"action": "apply", "hostId": "host", "requestId": "paired", "offeredTag": tag}
	require.Equal(t, "pending", post(false, request)["phase"])
	for range 100 {
		rows = append(rows, domain.UpdateBlocker{Kind: "provider", Probe: "unsupported", SessionID: strings.Repeat("s", 128)})
	}
	req := httptest.NewRequest("GET", "http://127.0.0.1/api/v1/daemon-update?inspect=1", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-AO-Expected-Host-ID", "host")
	w := httptest.NewRecorder()
	paired.ServeHTTP(w, req)
	require.Equal(t, 200, w.Code)
	require.Greater(t, w.Body.Len(), 16<<10)
	require.Contains(t, w.Body.String(), `"idleCheckedAt"`)
	require.Contains(t, w.Body.String(), `"unsupported"`)
	require.NotContains(t, w.Body.String(), `"decisionAt"`)
	poll := post(true, daemonupdate.HostMessage{Action: "poll", HostID: "host"})
	control, err := json.Marshal(poll)
	require.NoError(t, err)
	require.Less(t, len(control), 16<<10)
	require.NotContains(t, poll, "blockers")
	require.NotContains(t, poll, "idleCheckedAt")
	require.Equal(t, "pending", poll["phase"])
	require.NotContains(t, poll, "forceToken")
	if force {
		var status map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &status))
		request = map[string]string{"hostId": "host", "action": "force", "offeredTag": tag, "requestId": "force", "forceToken": status["forceToken"].(string)}
		require.Equal(t, true, post(false, request)["forced"])
		restart()
		require.Equal(t, true, post(false, request)["forced"])
		pickup := post(true, daemonupdate.HostMessage{HostID: "host", Action: "staging", Transaction: poll["transaction"].(string), Tag: tag})
		require.Contains(t, pickup["reason"], "ASB scheduler")
		require.Equal(t, true, pickup["forced"])
	} else {
		rows = nil
	}
	require.Equal(t, false, poll["autoUpdateWhenIdle"])
	require.Equal(t, feed.Targets[0].SHA256, poll["sha256"])
	msg := daemonupdate.HostMessage{Action: "claim", HostID: "host", Transaction: poll["transaction"].(string), Tag: tag}
	require.Equal(t, "switching", post(true, msg)["phase"])
	require.False(t, cfg.Gate.Enter())
	cfg.Installed = daemonupdate.Offer{Tag: tag, Commit: feed.SourceCommit, Schema: feed.SchemaCompatibility}
	restart()
	require.False(t, cfg.Gate.Enter())
	msg.Action, msg.Result = "result", "ready"
	post(true, msg)
	require.True(t, cfg.Gate.Enter())
	cfg.Gate.Leave()
	again := post(false, request)
	require.Equal(t, "idle", again["phase"])
	require.Equal(t, "ready", again["lastResult"])
	require.Equal(t, tag, again["installedTag"])
}
