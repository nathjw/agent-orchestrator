package controllers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/mobilebridge"
)

func lanOnlyBridge(t *testing.T) *BridgeService {
	t.Helper()
	return &BridgeService{
		LAN:         &fakeLAN{},
		ConfigPath:  filepath.Join(t.TempDir(), "mobile.json"),
		DefaultPort: 3011,
	}
}

func loadLANOnlyState(t *testing.T, path string) mobilebridge.State {
	t.Helper()
	state, err := mobilebridge.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func TestLoopbackOnlyPersistsAndRestores(t *testing.T) {
	bridge := lanOnlyBridge(t)
	bridge.PickLANHosts = func() []string { return []string{"192.168.1.42"} }
	before, err := bridge.EnableLoopbackOnly()
	if err != nil {
		t.Fatal(err)
	}
	after, err := bridge.EnableLoopbackOnly()
	if err != nil || after.Password != before.Password {
		t.Fatal("repeat loopback enable failed or changed the pairing password")
	}
	state := loadLANOnlyState(t, bridge.ConfigPath)
	if !state.Enabled || !state.LoopbackOnly || bridge.LAN.(*fakeLAN).bindHost != "127.0.0.1" {
		t.Fatal("loopback-only setup did not preserve local-only authenticated access")
	}
	if before.Host != "" || before.TailscaleHost != "" || len(before.Endpoints) != 0 {
		t.Fatal("loopback-only setup advertised network endpoints")
	}
	restarted := &BridgeService{LAN: &fakeLAN{}, ConfigPath: bridge.ConfigPath, DefaultPort: 3011}
	if err := restarted.RestoreOnBoot(state); err != nil {
		t.Fatal(err)
	}
	if !restarted.LAN.Running() || restarted.LAN.(*fakeLAN).bindHost != "127.0.0.1" {
		t.Fatal("restart widened the loopback listener or started a tunnel")
	}
	if _, err := restarted.Regenerate(); err != nil {
		t.Fatal(err)
	}
	if restarted.LAN.(*fakeLAN).bindHost != "127.0.0.1" {
		t.Fatal("password rotation widened local-only access")
	}
}

func TestLoopbackOnlyRefusesExistingLANListener(t *testing.T) {
	bridge := lanOnlyBridge(t)
	before, err := bridge.EnableLANOnly()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bridge.EnableLoopbackOnly(); err == nil {
		t.Fatal("local-only setup accepted an existing LAN listener")
	}
	if bridge.Status().Password != before.Password || loadLANOnlyState(t, bridge.ConfigPath).LoopbackOnly {
		t.Fatal("rejected setup changed the existing listener")
	}
}

func TestLoopbackOnlyControlResponse(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		bridge := lanOnlyBridge(t)
		if conflict {
			if _, err := bridge.EnableLANOnly(); err != nil {
				t.Fatal(err)
			}
		}
		controller := &MobileController{Bridge: bridge}
		response := httptest.NewRecorder()
		controller.EnableLoopbackOnly(response, httptest.NewRequest(http.MethodPost, "/api/v1/mobile/enable-loopback-only", nil))
		if conflict {
			if response.Code != http.StatusConflict {
				t.Fatalf("conflicting bind: status = %d", response.Code)
			}
			continue
		}
		var status MobileStatusResponse
		if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil {
			t.Fatal(err)
		}
		if response.Code != http.StatusOK || !status.LoopbackOnly || status.Warning != mobileUnencryptedWarning {
			t.Fatal("local-only response lost its bind mode or warning")
		}
	}
}
