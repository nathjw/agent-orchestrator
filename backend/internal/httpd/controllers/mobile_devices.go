package controllers

import (
	"net/http"
	"sort"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/aoagents/agent-orchestrator/backend/internal/mobilebridge"
)

// DeviceAccess is the roster's view of paired credentials.
type DeviceAccess interface {
	AccessDevices() []mobilebridge.AccessDevice
	ConnectedCredentials() map[string]bool
	RevokeDevice(id string) (bool, error)
}

// MobileDevicesController manages paired devices through loopback-only routes.
type MobileDevicesController struct{ Access DeviceAccess }

func writeRegistryUnavailable(w http.ResponseWriter, r *http.Request) {
	envelope.WriteAPIError(w, r, http.StatusServiceUnavailable, "unavailable", "DEVICE_REGISTRY_UNAVAILABLE", "Device credentials are unavailable", nil)
}

// List returns paired devices with current connection status.
func (c *MobileDevicesController) List(w http.ResponseWriter, r *http.Request) {
	if c.Access == nil {
		writeRegistryUnavailable(w, r)
		return
	}
	devices := c.Access.AccessDevices()
	connected := c.Access.ConnectedCredentials()
	out := make([]MobileDeviceResponse, 0, len(devices))
	for _, d := range devices {
		out = append(out, MobileDeviceResponse{ID: d.ID, Platform: d.Platform, DeviceName: d.Name, Live: connected[d.TokenHash], CreatedAt: d.CreatedAt, LastSeenAt: d.LastSeenAt})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Live != out[j].Live {
			return out[i].Live
		}
		return out[i].LastSeenAt.After(out[j].LastSeenAt)
	})
	envelope.WriteJSON(w, http.StatusOK, MobileDevicesResponse{Devices: out})
}

// Remove revokes a paired device credential.
func (c *MobileDevicesController) Remove(w http.ResponseWriter, r *http.Request) {
	if c.Access == nil {
		writeRegistryUnavailable(w, r)
		return
	}
	if _, err := c.Access.RevokeDevice(chi.URLParam(r, "id")); err != nil {
		envelope.WriteAPIError(w, r, http.StatusInternalServerError, "internal", "DEVICE_DELETE_FAILED", "Could not remove device", nil)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
