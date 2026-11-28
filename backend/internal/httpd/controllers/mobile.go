package controllers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/requestscope"
	"github.com/aoagents/agent-orchestrator/backend/internal/mobilebridge"
)

const mobileUnencryptedWarning = "Traffic on this connection is not encrypted. Only use it on a network you trust."

type mobileBridge interface {
	Status() MobileStatusResponse
	Enable() (MobileStatusResponse, error)
	EnableLANOnly() (MobileStatusResponse, error)
	EnableLoopbackOnly() (MobileStatusResponse, error)
	Disable() error
	Regenerate() (MobileStatusResponse, error)
	SetKeepAwake(on bool) (MobileStatusResponse, error)
	SetBrowserRemoteAccess(on bool) (MobileStatusResponse, error)
	SetKeepAwakeLid(on, lidClosed bool) (MobileStatusResponse, error)
}

// MobileController exposes the Connect Mobile bridge control endpoints
// (status/enable/disable/regenerate) over the loopback API, delegating to a
// mobileBridge and stamping the unencrypted-LAN warning onto every response.
type MobileController struct{ Bridge mobileBridge }

// NewPairingCode handles POST /api/v1/mobile/pairing-code. The route is
// loopback-only, so only this machine can let a new device in.
func (c *MobileController) NewPairingCode(w http.ResponseWriter, r *http.Request) {
	pairing, ok := c.Bridge.(interface {
		NewPairingCode() (PairingCodeResponse, error)
	})
	if !ok {
		envelope.WriteAPIError(w, r, http.StatusNotImplemented, "not_implemented", "DEVICE_PAIRING", "device pairing is unavailable", nil)
		return
	}
	result, err := pairing.NewPairingCode()
	if errors.Is(err, errRemoteAccessOff) {
		envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "REMOTE_ACCESS_OFF", err.Error(), nil)
		return
	}
	if err != nil {
		envelope.WriteAPIError(w, r, http.StatusInternalServerError, "internal", "DEVICE_PAIRING", err.Error(), nil)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	envelope.WriteJSON(w, http.StatusOK, result)
}

// PairDevice handles POST /api/v1/remote-host/devices: a device presents a
// pairing code or the pairing password and receives its own token.
func (c *MobileController) PairDevice(w http.ResponseWriter, r *http.Request) {
	pairing, ok := c.Bridge.(interface {
		PairDevice(code, name, platform string) (PairDeviceResponse, error)
	})
	if !ok {
		envelope.WriteAPIError(w, r, http.StatusNotImplemented, "not_implemented", "DEVICE_PAIRING", "device pairing is unavailable", nil)
		return
	}
	// Only a pairing code or the pairing password pairs a device.
	credential := requestscope.CredentialFrom(r.Context())
	if credential.Kind != requestscope.CredentialPairingCode && credential.Kind != requestscope.CredentialPassword {
		envelope.WriteAPIError(w, r, http.StatusForbidden, "forbidden", "DEVICE_PAIRING", "a pairing code is required", nil)
		return
	}
	var req PairDeviceRequest
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
			envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
			return
		}
	}
	code := ""
	if credential.Kind == requestscope.CredentialPairingCode {
		code = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	result, err := pairing.PairDevice(code, req.Name, req.Platform)
	switch {
	case errors.Is(err, errPairingCodeUsed):
		envelope.WriteAPIError(w, r, http.StatusUnauthorized, "unauthorized", "PAIRING_CODE_USED", err.Error(), nil)
		return
	case errors.Is(err, mobilebridge.ErrTooManyDevices):
		envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "TOO_MANY_DEVICES", err.Error(), nil)
		return
	case err != nil:
		envelope.WriteAPIError(w, r, http.StatusInternalServerError, "internal", "DEVICE_PAIRING", "could not pair the device", nil)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	envelope.WriteJSON(w, http.StatusOK, result)
}

// RequireDeviceCredentials handles POST /api/v1/mobile/require-device-credentials.
func (c *MobileController) RequireDeviceCredentials(w http.ResponseWriter, r *http.Request) {
	setter, ok := c.Bridge.(interface {
		SetRequireDeviceCredentials(bool) (MobileStatusResponse, error)
	})
	if !ok {
		envelope.WriteAPIError(w, r, http.StatusNotImplemented, "not_implemented", "DEVICE_PAIRING", "device pairing is unavailable", nil)
		return
	}
	var req SetRequireDeviceCredentialsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	res, err := setter.SetRequireDeviceCredentials(req.Enabled)
	if err != nil {
		envelope.WriteAPIError(w, r, http.StatusInternalServerError, "internal", "MOBILE_REQUIRE_DEVICE_CREDENTIALS", err.Error(), nil)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, withWarning(res))
}

// withWarning stamps the constant unencrypted-LAN warning onto any bridge
// response. The warning is not bridge-specific state — it's always present —
// so the controller guarantees it here rather than trusting every mobileBridge
// implementation (including test fakes) to set it.
func withWarning(res MobileStatusResponse) MobileStatusResponse {
	res.Warning = mobileUnencryptedWarning
	return res
}

// Status returns the current bridge status.
func (c *MobileController) Status(w http.ResponseWriter, r *http.Request) {
	envelope.WriteJSON(w, http.StatusOK, withWarning(c.Bridge.Status()))
}

// Enable turns the bridge on and returns the resulting status (with password).
func (c *MobileController) Enable(w http.ResponseWriter, r *http.Request) {
	res, err := c.Bridge.Enable()
	if err != nil {
		envelope.WriteAPIError(w, r, http.StatusInternalServerError, "internal", "MOBILE_ENABLE", err.Error(), nil)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, withWarning(res))
}

// EnableLANOnly turns on the authenticated LAN listener. Repeating it
// preserves the current password.
func (c *MobileController) EnableLANOnly(w http.ResponseWriter, r *http.Request) {
	res, err := c.Bridge.EnableLANOnly()
	if err != nil {
		envelope.WriteAPIError(w, r, http.StatusInternalServerError, "internal", "MOBILE_ENABLE_LAN_ONLY", err.Error(), nil)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, withWarning(res))
}

// EnableLoopbackOnly exposes authenticated host access on this machine alone.
func (c *MobileController) EnableLoopbackOnly(w http.ResponseWriter, r *http.Request) {
	res, err := c.Bridge.EnableLoopbackOnly()
	if err != nil {
		envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "MOBILE_ENABLE_LOOPBACK_ONLY", err.Error(), nil)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, withWarning(res))
}

// Disable turns the bridge off and returns the resulting status.
func (c *MobileController) Disable(w http.ResponseWriter, r *http.Request) {
	if err := c.Bridge.Disable(); err != nil {
		envelope.WriteAPIError(w, r, http.StatusInternalServerError, "internal", "MOBILE_DISABLE", err.Error(), nil)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, withWarning(c.Bridge.Status()))
}

// Regenerate rotates the connection password and returns the resulting status.
func (c *MobileController) Regenerate(w http.ResponseWriter, r *http.Request) {
	res, err := c.Bridge.Regenerate()
	if err != nil {
		envelope.WriteAPIError(w, r, http.StatusInternalServerError, "internal", "MOBILE_REGEN", err.Error(), nil)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, withWarning(res))
}

// KeepAwake turns the keep-this-Mac-awake option on or off.
func (c *MobileController) KeepAwake(w http.ResponseWriter, r *http.Request) {
	var body SetKeepAwakeRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "invalid_request", "MOBILE_KEEP_AWAKE", "invalid body", nil)
		return
	}
	var res MobileStatusResponse
	var err error
	if body.LidClosed != nil {
		res, err = c.Bridge.SetKeepAwakeLid(body.Enabled, *body.LidClosed)
	} else {
		res, err = c.Bridge.SetKeepAwake(body.Enabled)
	}
	if err != nil {
		envelope.WriteAPIError(w, r, http.StatusInternalServerError, "internal", "MOBILE_KEEP_AWAKE", err.Error(), nil)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, withWarning(res))
}

// BrowserRemoteAccess turns paired-device browser viewing and control on or
// off. Like the other mobile control routes, the LAN listener blocks this
// route so a phone cannot grant itself access.
func (c *MobileController) BrowserRemoteAccess(w http.ResponseWriter, r *http.Request) {
	var body SetBrowserRemoteAccessRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "invalid_request", "MOBILE_BROWSER_CONTROL", "invalid body", nil)
		return
	}
	res, err := c.Bridge.SetBrowserRemoteAccess(body.Enabled)
	if err != nil {
		envelope.WriteAPIError(w, r, http.StatusInternalServerError, "internal", "MOBILE_BROWSER_CONTROL", err.Error(), nil)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, withWarning(res))
}

// LANController is the runtime hook set the concrete bridge needs. httpd's
// LANManager + authState satisfy it (adapter wired in daemon.go).
type LANController interface {
	Start(port int) (int, error)
	StartLoopback(port int) (int, error)
	Stop(ctx context.Context) error
	Running() bool
	BoundPort() int
	SetPasswordHash(hash string)
	PasswordHash() string
}

// KeepAwakeController holds the machine awake independently of the listener.
// Start and Stop are idempotent.
type KeepAwakeController interface {
	Start() error
	Stop()
	Active() bool
	HasBattery() bool
	ConfigureLid(on, allowSetup bool) error
	LidStatus() (supported, active bool, reason string)
}

// BridgeService is the production mobileBridge. It persists state and drives
// the LAN listener. Password plaintext exists only transiently in the response.
type BridgeService struct {
	LAN         LANController
	ConfigPath  string
	DefaultPort int
	// PickLANHosts and PickTailscaleHosts resolve every advertised address.
	// Both are nil in production (daemon.go) and fall back to the real
	// candidate scans; tests inject stubs so status output does not depend on
	// the host machine's real network interfaces.
	//
	// Lists, not single addresses: the phone races every endpoint, so a machine
	// on both Wi-Fi and Ethernet must advertise both. Host and TailscaleHost are
	// derived from the head of each list so the singular fields and the list can
	// never disagree.
	PickLANHosts       func() []string
	PickTailscaleHosts func() []string
	// HostID is this machine's stable identity, echoed into the pairing code so
	// the phone can verify every endpoint it races against the machine it
	// actually paired with.
	HostID string

	// KeepAwake holds the machine awake while the user has opted in, independently
	// of the listener. Nil where the platform has no way to do it (everything but
	// macOS), which Status reports as unsupported.
	KeepAwake KeepAwakeController

	// Shared with the LAN listener. Nil disables device pairing.
	Devices *mobilebridge.AccessDevices
	Codes   *mobilebridge.PairingCodes
	// PushDevices lets revoking every device also remove its push registration.
	PushDevices DeviceRoster

	// OnBrowserRemoteAccessDisabled synchronously revokes live streams when the
	// desktop turns the additional browser-access gate off. It is nil until the
	// browser-live service is wired.
	OnBrowserRemoteAccessDisabled func()

	// transitionMu serializes every operation that changes persisted bridge
	// state or listener state. Status deliberately does not
	// take it, so a slow listener operation cannot freeze polling.
	transitionMu sync.Mutex

	// refusedAccountHash is the account token digest AO Cloud last refused
	// the machine's address publish for. AO Cloud answers one 401 for a link
	// no account lists and for a listed one whose credential it does not
	// accept, so this says only that AO Cloud refuses the link. Empty once a
	// publish is accepted.
	refusedMu          sync.Mutex
	refusedAccountHash string
	// listingNudge asks the address publisher to publish now instead of
	// waiting out its backoff. Buffered so a nudge is never lost or blocks.
	listingNudgeOnce sync.Once
	listingNudge     chan struct{}
}

func (b *BridgeService) lanHosts() []string {
	if b.PickLANHosts != nil {
		return b.PickLANHosts()
	}
	return mobilebridge.LocalPrivateIPv4s()
}

func (b *BridgeService) tailscaleHosts() []string {
	if b.PickTailscaleHosts != nil {
		return b.PickTailscaleHosts()
	}
	return mobilebridge.LocalTailscaleIPv4s()
}

// first is the head of a candidate list, or "" when there is none. Callers use
// it for the legacy singular Host/TailscaleHost fields.
func first(hosts []string) string {
	if len(hosts) == 0 {
		return ""
	}
	return hosts[0]
}

// NoteAccountListing records whether AO Cloud accepted the machine's address
// publish under the account token digest hash, so Status can tell a link AO
// Cloud accepts from one it refuses.
func (b *BridgeService) NoteAccountListing(hash string, accepted bool) {
	b.refusedMu.Lock()
	defer b.refusedMu.Unlock()
	if accepted {
		if b.refusedAccountHash == hash {
			b.refusedAccountHash = ""
		}
		return
	}
	b.refusedAccountHash = hash
}

func (b *BridgeService) accountLinkRefused(hash string) bool {
	b.refusedMu.Lock()
	defer b.refusedMu.Unlock()
	return hash != "" && b.refusedAccountHash == hash
}

// ListingNudges delivers a value whenever the address publisher should
// publish again at once, such as right after a device linked the machine.
func (b *BridgeService) ListingNudges() <-chan struct{} {
	b.listingNudgeOnce.Do(func() { b.listingNudge = make(chan struct{}, 1) })
	return b.listingNudge
}

func (b *BridgeService) nudgeListing() {
	b.listingNudgeOnce.Do(func() { b.listingNudge = make(chan struct{}, 1) })
	select {
	case b.listingNudge <- struct{}{}:
	default:
	}
}

// Status reports the current bridge state, host, and port. The plaintext
// password is included only while the bridge is enabled (loopback route only).
func (b *BridgeService) Status() MobileStatusResponse {
	st, _ := mobilebridge.Load(b.ConfigPath)
	enabled := st.Enabled && b.LAN.Running()
	lan := b.lanHosts()
	ts := b.tailscaleHosts()
	if st.LoopbackOnly {
		lan, ts = nil, nil
	}
	res := MobileStatusResponse{
		Enabled:             enabled,
		AccountLinked:       st.AccountTokenHash != "",
		AccountLinkRefused:  b.accountLinkRefused(st.AccountTokenHash),
		LoopbackOnly:        st.LoopbackOnly,
		Host:                first(lan),
		TailscaleHost:       first(ts),
		Port:                b.LAN.BoundPort(),
		Warning:             mobileUnencryptedWarning,
		BrowserRemoteAccess: st.BrowserRemoteAccess,
		Endpoints: mobilebridge.Endpoints(mobilebridge.EndpointInputs{
			LANHosts:       lan,
			TailscaleHosts: ts,
			Port:           b.LAN.BoundPort(),
		}),

		HostID:                   b.HostID,
		RequireDeviceCredentials: st.RequireDeviceCredentials,
	}
	if b.Devices != nil {
		if used := b.Devices.SharedLastUsed(mobilebridge.SharedPassword); !used.IsZero() {
			res.PasswordLastUsedAt = &used
		}
	}
	// Only surface the password while the bridge is actually enabled. This route
	// is reachable only on the loopback listener (the LAN listener 404s
	// /api/v1/mobile via lanControlBlock), so the plaintext never reaches a phone.
	if enabled {
		res.Password = st.Password
	}
	res.KeepAwake = b.keepAwakeStatus(st.KeepAwake, st.KeepAwakeLid)
	return res
}

// SetBrowserRemoteAccess persists the explicit browser-content opt-in. Turning
// it off revokes existing streams before the successful response is returned.
func (b *BridgeService) SetBrowserRemoteAccess(on bool) (MobileStatusResponse, error) {
	b.transitionMu.Lock()
	defer b.transitionMu.Unlock()
	st, err := mobilebridge.Load(b.ConfigPath)
	if err != nil {
		return MobileStatusResponse{}, err
	}
	st.BrowserRemoteAccess = on
	if err := mobilebridge.Save(b.ConfigPath, st); err != nil {
		return MobileStatusResponse{}, err
	}
	if !on && b.OnBrowserRemoteAccessDisabled != nil {
		b.OnBrowserRemoteAccessDisabled()
	}
	return b.Status(), nil
}

// AdvertisedEndpoints reports how this daemon can currently be reached, for
// the phone's refresh route. Same list Status carries, so the two cannot drift.
func (b *BridgeService) AdvertisedEndpoints() []mobilebridge.Endpoint {
	st, _ := mobilebridge.Load(b.ConfigPath)
	var lan, ts []string
	if !st.LoopbackOnly {
		lan, ts = b.lanHosts(), b.tailscaleHosts()
	}
	return mobilebridge.Endpoints(mobilebridge.EndpointInputs{
		LANHosts:       lan,
		TailscaleHosts: ts,
		Port:           b.LAN.BoundPort(),
	})
}

func (b *BridgeService) keepAwakeStatus(on, lidClosed bool) KeepAwakeStatus {
	if b.KeepAwake == nil {
		return KeepAwakeStatus{}
	}
	res := KeepAwakeStatus{
		Supported:  true,
		Enabled:    on,
		Active:     b.KeepAwake.Active(),
		HasBattery: b.KeepAwake.HasBattery(),
	}
	res.LidClosed = lidClosed
	res.LidSupported, res.LidActive, res.LidReason = b.KeepAwake.LidStatus()
	return res
}

// applyKeepAwakeLocked applies the user's wake choice independently of the
// mobile listener. The caller owns transitionMu.
func (b *BridgeService) applyKeepAwakeLocked(on, lidClosed bool) error {
	if b.KeepAwake == nil {
		return nil
	}
	if on {
		if err := b.KeepAwake.Start(); err != nil {
			return err
		}
		// Idle wake succeeded. Native lid failures are reported in LidReason,
		// and must not turn that success into an HTTP error.
		_ = b.KeepAwake.ConfigureLid(lidClosed, false)
		return nil
	}
	b.KeepAwake.Stop()
	return nil
}

// SetKeepAwake persists the keep-awake choice and applies it immediately.
func (b *BridgeService) SetKeepAwake(on bool) (MobileStatusResponse, error) {
	b.transitionMu.Lock()
	defer b.transitionMu.Unlock()

	if b.KeepAwake == nil {
		return MobileStatusResponse{}, errors.New("keeping this machine awake is only supported on macOS")
	}
	st, err := mobilebridge.Load(b.ConfigPath)
	if err != nil && !os.IsNotExist(err) {
		return MobileStatusResponse{}, err
	}
	previous := st
	st.KeepAwake = on
	if err := mobilebridge.Save(b.ConfigPath, st); err != nil {
		return MobileStatusResponse{}, err
	}
	if err := b.applyKeepAwakeLocked(on, st.KeepAwakeLid); err != nil {
		return MobileStatusResponse{}, errors.Join(err, mobilebridge.Save(b.ConfigPath, previous))
	}
	return b.Status(), nil
}

// SetKeepAwakeLid is desktop-local like the existing mobile control endpoint.
// Older requests omit lidClosed and retain the separately saved lid preference.
func (b *BridgeService) SetKeepAwakeLid(on, lidClosed bool) (MobileStatusResponse, error) {
	b.transitionMu.Lock()
	defer b.transitionMu.Unlock()
	if b.KeepAwake == nil {
		return MobileStatusResponse{}, errors.New("keeping this machine awake is only supported on macOS")
	}
	if lidClosed {
		supported, _, reason := b.KeepAwake.LidStatus()
		if !supported {
			if reason == "isolated_data_dir" {
				return MobileStatusResponse{}, errors.New("closed-lid wakefulness is disabled for custom or isolated AO_DATA_DIR directories; use the default ~/.ao/data directory to enable it")
			}
			return MobileStatusResponse{}, errors.New("closed-lid wakefulness requires a supported Apple Silicon MacBook (macOS 13–27) and the desktop helper")
		}
	}
	st, err := mobilebridge.Load(b.ConfigPath)
	if err != nil && !os.IsNotExist(err) {
		return MobileStatusResponse{}, err
	}
	// Register before committing a new opt-in; failure preserves both preferences.
	if lidClosed && !st.KeepAwakeLid {
		if err := b.KeepAwake.ConfigureLid(false, true); err != nil {
			return MobileStatusResponse{}, err
		}
	}
	previous := st
	st.KeepAwake, st.KeepAwakeLid = on, lidClosed
	if err := mobilebridge.Save(b.ConfigPath, st); err != nil {
		return MobileStatusResponse{}, err
	}
	if err := b.applyKeepAwakeLocked(on, st.KeepAwakeLid); err != nil {
		return MobileStatusResponse{}, errors.Join(err, mobilebridge.Save(b.ConfigPath, previous))
	}
	return b.Status(), nil
}

// enableWithPasswordLocked performs an enable or password rotation while the
// caller owns transitionMu.
func (b *BridgeService) enableWithPasswordLocked(pw string, loopbackOnly bool) (MobileStatusResponse, error) {
	// Snapshot state so we can roll back the in-memory side effects (armed hash,
	// running listener) if we fail before durable state is written. Otherwise a
	// failed enable would leave a LAN listener open on 0.0.0.0 with the new
	// password while persisted state/UI still say the bridge is off.
	prevHash := b.LAN.PasswordHash()
	wasRunning := b.LAN.Running()
	prevSt, _ := mobilebridge.Load(b.ConfigPath)

	b.applyPasswordLogin(prevSt)

	// A fresh listener must be armed before binding. For an already-running
	// listener, wait until persistence succeeds before rotating the hash: a
	// failed save must not disconnect currently authenticated clients.
	nextHash := mobilebridge.HashPassword(pw)
	if !wasRunning {
		b.LAN.SetPasswordHash(nextHash)
	}
	start := b.LAN.Start
	if loopbackOnly {
		start = b.LAN.StartLoopback
	}
	port, err := start(b.DefaultPort)
	if err != nil {
		if !wasRunning {
			b.LAN.SetPasswordHash(prevHash) // Start failed: undo the hash swap.
		}
		return MobileStatusResponse{}, err
	}
	// Preserve wake and device preferences while rotating credentials.
	retired := prevSt.RetiredPasswordHash
	accountTokenHash := prevSt.AccountTokenHash
	accountToken := prevSt.AccountToken
	accountTokenOwner := prevSt.AccountTokenOwner
	if prevSt.Password != "" && prevSt.Password != pw {
		// ponytail: retain only one revoked password across daemon restarts;
		// keep more history only if multi-rotation stale clients are observed.
		retired = mobilebridge.HashPassword(prevSt.Password)
		// Password rotation is the user's credential-revocation action. A
		// previously synced account token must not bypass it.
		accountTokenHash = ""
		accountToken = ""
		accountTokenOwner = ""
	}
	nextSt := mobilebridge.State{Enabled: true, Password: pw, LastPort: port, RetiredPasswordHash: retired, AccountTokenHash: accountTokenHash, AccountToken: accountToken, AccountTokenOwner: accountTokenOwner, RequireDeviceCredentials: prevSt.RequireDeviceCredentials, KeepAwake: prevSt.KeepAwake, KeepAwakeLid: prevSt.KeepAwakeLid, BrowserRemoteAccess: prevSt.BrowserRemoteAccess, LoopbackOnly: loopbackOnly}
	if err := mobilebridge.Save(b.ConfigPath, nextSt); err != nil {
		// Persist failed after the listener came up. A running listener still
		// serves the old hash; a fresh enable must tear the listener back down.
		if !wasRunning {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = b.LAN.Stop(ctx)
			b.LAN.SetPasswordHash(prevHash)
		}
		return MobileStatusResponse{}, err
	}
	// Revoke only after the new password is saved, so a failed rotation keeps every device.
	var revokeErr error
	if prevSt.Password != "" && prevSt.Password != pw {
		revokeErr = b.revokeAllDevices()
	}
	if wasRunning {
		b.LAN.SetPasswordHash(nextHash)
	}
	if accountTokenHash != prevSt.AccountTokenHash {
		if setter, ok := b.LAN.(interface{ SetAccountTokenHash(string) }); ok {
			setter.SetAccountTokenHash(accountTokenHash)
		}

	}
	if revokeErr != nil {
		return MobileStatusResponse{}, fmt.Errorf("the password changed, but device tokens were not revoked: %w", revokeErr)
	}
	return b.Status(), nil
}

// RestoreOnBoot restores the authenticated listener and wake preference without rotating credentials.
func (b *BridgeService) RestoreOnBoot(state mobilebridge.State) error {
	b.transitionMu.Lock()
	defer b.transitionMu.Unlock()

	// Restore wake ownership even with mobile disabled or a failed listener bind.
	// This path must not start listeners or rotate credentials.
	wakeErr := b.applyKeepAwakeLocked(state.KeepAwake, state.KeepAwakeLid)
	if !state.Enabled {
		return wakeErr
	}

	prevHash := b.LAN.PasswordHash()
	accountSetter, hasAccountSetter := b.LAN.(interface {
		SetAccountTokenHash(string)
		AccountTokenHash() string
	})
	previousAccountHash := ""
	if hasAccountSetter {
		previousAccountHash = accountSetter.AccountTokenHash()
	}
	if state.RetiredPasswordHash != "" {
		b.LAN.SetPasswordHash(state.RetiredPasswordHash)
	}
	b.LAN.SetPasswordHash(mobilebridge.HashPassword(state.Password))
	if setter, ok := b.LAN.(interface{ SetAccountTokenHash(string) }); ok {
		setter.SetAccountTokenHash(state.AccountTokenHash)
	}
	b.applyPasswordLogin(state)
	start := b.LAN.Start
	if state.LoopbackOnly {
		start = b.LAN.StartLoopback
	}
	_, err := start(state.LastPort)
	if err != nil {
		b.LAN.SetPasswordHash(prevHash)
		if hasAccountSetter {
			accountSetter.SetAccountTokenHash(previousAccountHash)
		}
		return errors.Join(err, wakeErr)
	}
	return wakeErr
}

var (
	errRemoteAccessOff = errors.New("remote access is off; turn it on before pairing a device")
	errPairingCodeUsed = errors.New("the pairing code is used or expired; make a new one")
)

func (b *BridgeService) applyPasswordLogin(st mobilebridge.State) {
	if setter, ok := b.LAN.(interface{ SetPasswordLoginDisabled(bool) }); ok {
		setter.SetPasswordLoginDisabled(st.RequireDeviceCredentials)
	}
}

func (b *BridgeService) revokeAllDevices() error {
	if b.Codes != nil {
		b.Codes.Clear()
	}
	if b.Devices != nil {
		devices := b.Devices.List()
		if err := b.Devices.RevokeAll(); err != nil {
			return err
		}
		if lan, ok := b.LAN.(interface{ DisconnectCredential(string) }); ok {
			for _, device := range devices {
				lan.DisconnectCredential(device.TokenHash)
			}
		}
	}
	// Best effort: access is already revoked.
	if b.PushDevices != nil {
		for _, device := range b.PushDevices.List() {
			_ = b.PushDevices.Delete(device.InstallID)
		}
	}
	return nil
}

// NewPairingCode makes a one-time code for a new device.
func (b *BridgeService) NewPairingCode() (PairingCodeResponse, error) {
	if b.Codes == nil || b.Devices == nil {
		return PairingCodeResponse{}, errors.New("device pairing is unavailable")
	}
	st, err := mobilebridge.Load(b.ConfigPath)
	if err != nil {
		return PairingCodeResponse{}, err
	}
	if !st.Enabled || !b.LAN.Running() {
		return PairingCodeResponse{}, errRemoteAccessOff
	}
	code, expiresAt, err := b.Codes.Issue()
	if err != nil {
		return PairingCodeResponse{}, err
	}
	return PairingCodeResponse{Code: code, ExpiresAt: expiresAt.UTC()}, nil
}

// PairDevice gives a device its own token. An empty code means it presented the password.
func (b *BridgeService) PairDevice(code, name, platform string) (PairDeviceResponse, error) {
	if b.Codes == nil || b.Devices == nil {
		return PairDeviceResponse{}, errors.New("device pairing is unavailable")
	}
	credential := string(requestscope.CredentialPassword)
	if code != "" {
		if !b.Codes.Consume(code) {
			return PairDeviceResponse{}, errPairingCodeUsed
		}
		credential = string(requestscope.CredentialPairingCode)
	}
	device, token, err := b.Devices.Issue(name, platform, time.Now())
	if err != nil {
		return PairDeviceResponse{}, err
	}
	return PairDeviceResponse{HostID: b.HostID, DeviceID: device.ID, Token: token, Credential: credential}, nil
}

// SetRequireDeviceCredentials turns the pairing password off or on.
func (b *BridgeService) SetRequireDeviceCredentials(on bool) (MobileStatusResponse, error) {
	b.transitionMu.Lock()
	defer b.transitionMu.Unlock()
	st, err := mobilebridge.Load(b.ConfigPath)
	if err != nil {
		return MobileStatusResponse{}, err
	}
	if st.RequireDeviceCredentials != on {
		st.RequireDeviceCredentials = on
		if err := mobilebridge.Save(b.ConfigPath, st); err != nil {
			return MobileStatusResponse{}, err
		}
	}
	b.applyPasswordLogin(st)
	return b.Status(), nil
}

// AccessDevices lists the devices that hold their own token.
func (b *BridgeService) AccessDevices() []mobilebridge.AccessDevice {
	if b.Devices == nil {
		return nil
	}
	return b.Devices.List()
}

// ConnectedCredentials returns the SHA-256 of each credential with an open connection.
func (b *BridgeService) ConnectedCredentials() map[string]bool {
	if lan, ok := b.LAN.(interface{ ConnectedCredentials() map[string]bool }); ok {
		return lan.ConnectedCredentials()
	}
	return map[string]bool{}
}

// AccountDevices returns the account token's SHA-256, empty when unlinked, and its last use.
func (b *BridgeService) AccountDevices() (tokenHash string, lastUsed time.Time) {
	st, _ := mobilebridge.Load(b.ConfigPath)
	if st.AccountTokenHash == "" || b.Devices == nil {
		return st.AccountTokenHash, time.Time{}
	}
	return st.AccountTokenHash, b.Devices.SharedLastUsed(mobilebridge.SharedAccount)
}

// RevokeDevice revokes a device and returns its push install ID.
func (b *BridgeService) RevokeDevice(id string) (installID string, found bool, err error) {
	if b.Devices == nil {
		return "", false, nil
	}
	device, found, err := b.Devices.Revoke(id)
	if err != nil || !found {
		return "", found, err
	}
	if lan, ok := b.LAN.(interface{ DisconnectCredential(string) }); ok {
		lan.DisconnectCredential(device.TokenHash)
	}
	return device.InstallID, true, nil
}

// UnlinkAccount revokes the account token, cutting off every account device.
func (b *BridgeService) UnlinkAccount() error {
	b.transitionMu.Lock()
	defer b.transitionMu.Unlock()
	st, err := mobilebridge.Load(b.ConfigPath)
	if err != nil {
		return err
	}
	if st.AccountTokenHash == "" {
		return nil
	}
	st.AccountTokenHash, st.AccountToken, st.AccountTokenOwner = "", "", ""
	if err := mobilebridge.Save(b.ConfigPath, st); err != nil {
		return err
	}
	if setter, ok := b.LAN.(interface{ SetAccountTokenHash(string) }); ok {
		setter.SetAccountTokenHash("")
	}

	return nil
}

// Enable generates a fresh password and starts the LAN listener. If it is
// already running, the password changes only after the new state is saved.
func (b *BridgeService) Enable() (MobileStatusResponse, error) {
	b.transitionMu.Lock()
	defer b.transitionMu.Unlock()
	st, _ := mobilebridge.Load(b.ConfigPath)
	if st.LoopbackOnly && b.LAN.Running() {
		return MobileStatusResponse{}, errors.New("disable the loopback-only listener before enabling LAN access")
	}

	pw, err := mobilebridge.GeneratePassword()
	if err != nil {
		return MobileStatusResponse{}, err
	}
	return b.enableWithPasswordLocked(pw, false)
}

// EnableLANOnly starts the authenticated LAN listener. An already-running
// bridge keeps its password so paired clients are not dropped.
func (b *BridgeService) EnableLANOnly() (MobileStatusResponse, error) {
	b.transitionMu.Lock()
	defer b.transitionMu.Unlock()

	st, err := mobilebridge.Load(b.ConfigPath)
	if err != nil {
		return MobileStatusResponse{}, err
	}
	if st.LoopbackOnly && b.LAN.Running() {
		return MobileStatusResponse{}, errors.New("disable the loopback-only listener before enabling LAN access")
	}
	if st.Enabled && b.LAN.Running() {
		return b.Status(), nil
	}
	pw, err := mobilebridge.GeneratePassword()
	if err != nil {
		return MobileStatusResponse{}, err
	}
	return b.enableWithPasswordLocked(pw, false)
}

// EnableLoopbackOnly uses the ordinary authenticated host API without LAN
// exposure.
func (b *BridgeService) EnableLoopbackOnly() (MobileStatusResponse, error) {
	b.transitionMu.Lock()
	defer b.transitionMu.Unlock()
	st, err := mobilebridge.Load(b.ConfigPath)
	if err != nil {
		return MobileStatusResponse{}, err
	}
	if b.LAN.Running() && !st.LoopbackOnly {
		return MobileStatusResponse{}, errors.New("listener already exposed on LAN; run `ao remote-host disable` before loopback-only setup")
	}
	if b.LAN.Running() {
		if _, err := b.LAN.StartLoopback(b.LAN.BoundPort()); err != nil {
			return MobileStatusResponse{}, err
		}
		return b.Status(), nil
	}
	pw, err := mobilebridge.GeneratePassword()
	if err != nil {
		return MobileStatusResponse{}, err
	}
	return b.enableWithPasswordLocked(pw, true)
}

// Regenerate rotates the pairing password, which revokes every device and unlinks the account.
func (b *BridgeService) Regenerate() (MobileStatusResponse, error) {
	b.transitionMu.Lock()
	defer b.transitionMu.Unlock()

	pw, err := mobilebridge.GeneratePassword()
	if err != nil {
		return MobileStatusResponse{}, err
	}
	st, err := mobilebridge.Load(b.ConfigPath)
	if err != nil {
		return MobileStatusResponse{}, err
	}
	return b.enableWithPasswordLocked(pw, st.LoopbackOnly) // rotate → drops current phone (new hash)
}

// Disable stops the LAN listener and persists the disabled state.
func (b *BridgeService) Disable() error {
	b.transitionMu.Lock()
	defer b.transitionMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// The independent wake choice remains active until explicitly turned off.
	stopErr := b.LAN.Stop(ctx)
	if stopErr != nil && b.LAN.Running() {
		return stopErr
	}
	// Forced cleanup can finish after the graceful-shutdown deadline. Persist
	// the disabled preference once stopped, while still returning that error.
	st, _ := mobilebridge.Load(b.ConfigPath)
	st.Enabled = false
	return errors.Join(stopErr, mobilebridge.Save(b.ConfigPath, st))
}

// ShutdownKeepAwake releases the sleep assertion on the way out. caffeinate
// also exits on its own when the daemon does (-w), so this only makes a clean
// quit release it without waiting on that. The preference stays set.
func (b *BridgeService) ShutdownKeepAwake() {
	b.transitionMu.Lock()
	defer b.transitionMu.Unlock()

	if b.KeepAwake != nil {
		b.KeepAwake.Stop()
	}
}
