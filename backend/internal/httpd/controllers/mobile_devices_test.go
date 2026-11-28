package controllers_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/mobilebridge"
)

func TestRosterRoutesBlockedOnLANListener(t *testing.T) {
	for _, path := range []string{"/api/v1/mobile/devices", "/api/v1/mobile/devices/i1"} {
		if !httpd.IsLANControlBlockedPathForTest(path) {
			t.Fatalf("%s must be blocked on the LAN listener — a phone must not read or change the roster", path)
		}
	}
}

// TestRosterMountedRoutesAreLANBlocked walks the actual routes
// mountMobileDevices registers on the real router and asserts every one of
// them is reported blocked by isLANControlBlockedPath. Unlike
// TestRosterRoutesBlockedOnLANListener (which restates two path literals),
// this test fails if the roster routes are ever moved or aliased off the
// /api/v1/mobile prefix, since it derives its path list from the router
// itself rather than from a hardcoded string.
func TestRosterMountedRoutesAreLANBlocked(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := httpd.NewRouterWithControl(config.Config{}, log, nil,
		httpd.APIDeps{}, httpd.ControlDeps{})

	checked := 0
	err := chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if !strings.HasPrefix(route, "/api/v1/mobile/devices") {
			return nil
		}
		checked++
		concrete := strings.ReplaceAll(route, "{id}", "i1")
		if !httpd.IsLANControlBlockedPathForTest(concrete) {
			t.Errorf("%s %s is mounted but not blocked on the LAN listener", method, concrete)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk router: %v", err)
	}
	if checked == 0 {
		t.Fatal("no /api/v1/mobile/devices routes were mounted — router wiring changed?")
	}
}

func TestDeviceRosterUnavailableWithoutAccess(t *testing.T) {
	c := &controllers.MobileDevicesController{}
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "/api/v1/mobile/devices/device", nil)
		if method == http.MethodGet {
			c.List(w, r)
		} else {
			c.Remove(w, r)
		}
		if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "DEVICE_REGISTRY_UNAVAILABLE") {
			t.Fatalf("%s: %d %s", method, w.Code, w.Body.String())
		}
	}
}

type accessRoster struct{ devices []mobilebridge.AccessDevice }

func (a accessRoster) AccessDevices() []mobilebridge.AccessDevice { return a.devices }
func (accessRoster) ConnectedCredentials() map[string]bool        { return map[string]bool{"live-hash": true} }
func (accessRoster) RevokeDevice(string) (bool, error)            { return false, nil }

func TestDeviceRosterPrefersLiveCredentials(t *testing.T) {
	now := time.Now().UTC()
	c := &controllers.MobileDevicesController{Access: accessRoster{devices: []mobilebridge.AccessDevice{
		{ID: "recent", TokenHash: "offline-hash", LastSeenAt: now},
		{ID: "live", TokenHash: "live-hash", LastSeenAt: now.Add(-time.Hour)},
	}}}
	w := httptest.NewRecorder()
	c.List(w, httptest.NewRequest(http.MethodGet, "/api/v1/mobile/devices", nil))
	var body controllers.MobileDevicesResponse
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusOK || len(body.Devices) != 2 || body.Devices[0].ID != "live" || !body.Devices[0].Live {
		t.Fatalf("roster: %d %+v", w.Code, body)
	}
	if strings.Contains(w.Body.String(), "hash") {
		t.Fatal("credential hashes leaked into roster")
	}
}
