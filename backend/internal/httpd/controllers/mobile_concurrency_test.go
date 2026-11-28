package controllers

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/mobilebridge"
)

// concurrencyLAN is a channel-controlled, race-safe LANController. The
// production LAN manager owns its own synchronization; this fake does the same
// so race failures in these tests identify BridgeService rather than the fake.
type concurrencyLAN struct {
	mu sync.Mutex

	running bool
	bound   int
	hash    string

	startEntered chan struct{}
	startRelease chan struct{}
	stopEntered  chan struct{}
	startOnce    sync.Once
	stopOnce     sync.Once
}

func (f *concurrencyLAN) Start(port int) (int, error) {
	if f.startEntered != nil {
		f.startOnce.Do(func() { close(f.startEntered) })
	}
	if f.startRelease != nil {
		<-f.startRelease
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running = true
	f.bound = port
	return port, nil
}

func (f *concurrencyLAN) StartLoopback(port int) (int, error) { return f.Start(port) }

func (f *concurrencyLAN) Stop(context.Context) error {
	if f.stopEntered != nil {
		f.stopOnce.Do(func() { close(f.stopEntered) })
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running = false
	f.bound = 0
	return nil
}

func (f *concurrencyLAN) Running() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running
}

func (f *concurrencyLAN) BoundPort() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bound
}

func (f *concurrencyLAN) SetPasswordHash(hash string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hash = hash
}

func (f *concurrencyLAN) PasswordHash() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hash
}

// Removing the transition mutex lets Disable reach LAN.Stop while Enable is
// still inside LAN.Start. Besides overlapping listener operations, the later
// Enable save can overwrite the disabled state with a password/hash for a
// listener the caller expected Disable to stop.
func TestBridgeSerializesConcurrentEnableAndDisable(t *testing.T) {
	startEntered := make(chan struct{})
	startRelease := make(chan struct{})
	stopEntered := make(chan struct{})
	lan := &concurrencyLAN{
		startEntered: startEntered,
		startRelease: startRelease,
		stopEntered:  stopEntered,
	}
	bridge := &BridgeService{
		LAN:                lan,
		ConfigPath:         filepath.Join(t.TempDir(), "mobile.json"),
		DefaultPort:        3011,
		PickLANHosts:       func() []string { return nil },
		PickTailscaleHosts: func() []string { return nil },
	}

	enableDone := make(chan error, 1)
	go func() {
		_, err := bridge.Enable()
		enableDone <- err
	}()
	awaitSignal(t, startEntered, "Enable to enter LAN.Start")

	disableCalling := make(chan struct{})
	disableDone := make(chan error, 1)
	go func() {
		close(disableCalling)
		disableDone <- bridge.Disable()
	}()
	awaitSignal(t, disableCalling, "Disable goroutine to start")

	overlapped := false
	select {
	case <-stopEntered:
		overlapped = true
	case <-time.After(100 * time.Millisecond):
		// Disable is waiting at the transition boundary, as required.
	}
	close(startRelease)
	if err := awaitResult(t, enableDone, "Enable"); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	if err := awaitResult(t, disableDone, "Disable"); err != nil {
		t.Fatalf("Disable: %v", err)
	}
	if overlapped {
		t.Fatal("Disable reached LAN.Stop before Enable completed LAN.Start")
	}

	state, err := mobilebridge.Load(bridge.ConfigPath)
	if err != nil {
		t.Fatalf("load final state: %v", err)
	}
	if state.Enabled || lan.Running() {
		t.Fatalf("final bridge state disagrees: persisted enabled=%t, listener running=%t", state.Enabled, lan.Running())
	}
	if state.Password == "" || !mobilebridge.PasswordMatches(lan.PasswordHash(), state.Password) {
		t.Fatal("persisted password and armed listener hash disagree after serialized transitions")
	}
}

func awaitSignal(t *testing.T, ch <-chan struct{}, operation string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for %s", operation)
	}
}

func awaitResult(t *testing.T, ch <-chan error, operation string) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for %s", operation)
		return nil
	}
}
