package controllers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/requestscope"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/daemonupdate"
)

type DaemonUpdateController struct {
	HostID  string
	Service *daemonupdate.Service
}

func (c DaemonUpdateController) Register(r chi.Router) {
	r.Get("/daemon-update", c.device)
	r.Post("/daemon-update", c.device)
}

func (c DaemonUpdateController) device(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cred := requestscope.CredentialFrom(r.Context())
	if !requestscope.IsLAN(r.Context()) || cred.Kind != requestscope.CredentialDevice || cred.DeviceID == "" {
		envelope.WriteAPIError(w, r, 403, "forbidden", "DEVICE_REQUIRED", "A paired device is required", nil)
		return
	}
	if c.Service == nil || c.HostID == "" {
		updateError(w, r, errors.New("unavailable"))
		return
	}
	if r.Method == http.MethodPost {
		var in DaemonUpdateRequest
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if !decodeUpdate(r, &in) || in.HostID != c.HostID {
			updateError(w, r, daemonupdate.ErrInvalid)
			return
		}
		var policy *bool
		switch in.Action {
		case "apply":
		case "enable-auto", "disable-auto":
			enabled := in.Action == "enable-auto"
			policy = &enabled
		default:
			updateError(w, r, daemonupdate.ErrInvalid)
			return
		}
		if err := c.Service.Request(r.Context(), in.HostID, in.RequestID, in.OfferedTag, policy); err != nil {
			updateError(w, r, err)
			return
		}
	}
	envelope.WriteJSON(w, http.StatusOK, c.status(c.Service.Status()))
}

func (c DaemonUpdateController) status(st daemonupdate.State) DaemonUpdateStatus {
	return DaemonUpdateStatus{HostID: c.HostID, Mode: st.Mode, InstalledTag: st.Current, OfferedTag: st.Offered.Tag,
		CheckedAt: st.CheckedAt, CheckError: st.CheckError, AutoUpdateWhenIdle: st.Auto, Phase: st.Phase, Reason: st.Reason, RequestID: st.RequestID,
		Automatic: st.Automatic, LastResult: st.LastResult, LastTag: st.LastTag, FinishedAt: st.FinishedAt}
}

// Host is mounted only under the physical loopback control surface.
func (c DaemonUpdateController) Host(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if c.Service == nil || requestscope.IsLAN(r.Context()) || c.Service.Status().Mode != daemonupdate.ASB {
		envelope.WriteAPIError(w, r, 404, "not_found", "NOT_FOUND", "Not found", nil)
		return
	}
	var msg daemonupdate.HostMessage
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if !decodeUpdate(r, &msg) {
		updateError(w, r, daemonupdate.ErrInvalid)
		return
	}
	if err := c.Service.Host(r.Context(), msg); err != nil {
		updateError(w, r, err)
		return
	}
	st := c.Service.Status()
	envelope.WriteJSON(w, http.StatusOK, struct {
		DaemonUpdateStatus
		Transaction string `json:"transaction"`
		SHA256      string `json:"sha256"`
	}{c.status(st), st.Transaction, st.Offered.SHA256})
}

func updateError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, daemonupdate.ErrInvalid):
		envelope.WriteAPIError(w, r, 400, "bad_request", "INVALID_UPDATE", "Invalid daemon update request", nil)
	case errors.Is(err, daemonupdate.ErrConflict):
		envelope.WriteAPIError(w, r, 409, "conflict", "UPDATE_CONFLICT", "Refresh the host update status and retry", nil)
	default:
		envelope.WriteAPIError(w, r, 503, "unavailable", "UPDATE_UNAVAILABLE", "Daemon update state unavailable", nil)
	}
}

func decodeUpdate(r *http.Request, dst any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(dst) == nil && dec.Decode(new(any)) == io.EOF
}
