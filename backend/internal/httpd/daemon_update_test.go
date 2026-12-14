package httpd

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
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
	require.False(t, svc.Status().Auto)
	check(lan.handler, path, token, "", "", "host", 200)
	check(lan.handler, path, token, policy, "", "host", 200)
	check(lan.handler, path, token, policy, "", "host", 200)
	require.True(t, svc.Status().Auto)
	check(lan.handler, path, token, strings.Replace(policy, "enable-auto", "disable-auto", 1), "", "host", 409)
	require.True(t, gate.Pause())
	check(lan.handler, "/api/v1/sessions", token, "{}", "", "host", 503)
	check(lan.handler, path, token, "", "", "host", 200)
	gate.Resume()
	_, _, err = devices.Revoke(device.ID)
	require.NoError(t, err)
	check(lan.handler, path, token, policy, "", "host", 401)
}
