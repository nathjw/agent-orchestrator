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
		if !decodeUpdate(r, &in) || in.HostID != c.HostID || (in.ForceToken != "" && in.Action != "force") {
			updateError(w, r, daemonupdate.ErrInvalid)
			return
		}
		var err error
		switch in.Action {
		case "check":
			if in.OfferedTag != "" {
				err = daemonupdate.ErrInvalid
			} else {
				err = c.Service.CheckNow(r.Context(), in.HostID, in.RequestID)
			}
		case "force":
			err = c.Service.Force(r.Context(), in.HostID, in.RequestID, in.OfferedTag, in.ForceToken)
		case "apply":
			err = c.Service.Request(r.Context(), in.HostID, in.RequestID, in.OfferedTag, nil)
		case "enable-auto", "disable-auto":
			enabled := in.Action == "enable-auto"
			err = c.Service.Request(r.Context(), in.HostID, in.RequestID, in.OfferedTag, &enabled)
		default:
			err = daemonupdate.ErrInvalid
		}
		if err != nil {
			updateError(w, r, err)
			return
		}
	}
	if r.Method == http.MethodGet && r.URL.Query().Get("inspect") == "1" {
		c.Service.Inspect(r.Context())
	}
	st := c.Service.Status()
	// Device-only diagnostics. The loopback ASB control envelope is capped at 16 KiB.
	status := c.status(st)
	status.ForceToken, status.LastFailure = st.ForceToken, st.LastFailure
	status.WaitingSince, status.DecisionAt, status.HostTime = st.WaitingSince, st.DecisionAt, st.HostTime
	status.NextIdleRetryAt = st.NextIdleRetryAt()
	if obs := st.Observation; obs != nil {
		status.IdleCheckedAt = obs.IdleCheckedAt
		for _, row := range obs.Blockers {
			status.Blockers = append(status.Blockers, DaemonUpdateBlocker(row))
		}
	}
	envelope.WriteJSON(w, http.StatusOK, status)
}

func (c DaemonUpdateController) status(st daemonupdate.State) DaemonUpdateStatus {
	checkState := "idle"
	if st.Checking || st.CheckQueued && st.Mode == daemonupdate.Bare {
		checkState = "checking"
	} else if st.CheckQueued {
		checkState = "queued"
	}
	return DaemonUpdateStatus{CheckState: checkState, NextCheckAt: st.NextCheckAt(),
		HostID: c.HostID, Mode: st.Mode, InstalledTag: st.Current, OfferedTag: st.Offered.Tag,
		CheckedAt: st.CheckedAt, CheckError: st.CheckError, AutoUpdateWhenIdle: st.Auto, Phase: st.Phase, Reason: st.Reason, RequestID: st.RequestID,
		Forced: st.Forced, Automatic: st.Automatic, LastResult: st.LastResult, LastTag: st.LastTag, FinishedAt: st.FinishedAt}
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
