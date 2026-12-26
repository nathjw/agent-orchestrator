package httpd

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/cdc"
	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/mobilebridge"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/project"
)

type androidProjects struct {
	project.Manager
	seq atomic.Int64
}

func (p *androidProjects) List(context.Context) ([]project.Summary, error) {
	return []project.Summary{{ID: "lab", Name: fmt.Sprintf("Lab %d", p.seq.Load()), Kind: "scratch"}}, nil
}

func (p *androidProjects) LatestSeq(context.Context) (int64, error) { return p.seq.Load(), nil }

func (*androidProjects) EventsAfter(context.Context, int64, int) ([]cdc.Event, error) {
	return nil, nil
}

// Run from AndroidTransportTest with private pipes and a temporary directory.
// Only the project catalog and CDC source are substituted. No public bind,
// primary listener, real profiles, queue service or executor.
func TestAndroidSecondaryFixture(t *testing.T) {
	dir := os.Getenv("AO_ANDROID_TEST_DIR")
	if dir == "" {
		t.Skip("requires Android test driver")
	}
	t.Setenv("AO_DATA_DIR", t.TempDir())
	devices, err := mobilebridge.LoadAccessDevices(mobilebridge.AccessDevicesPath(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	codes := mobilebridge.NewPairingCodes(nil)
	bridge := &controllers.BridgeService{HostID: "test-android", Devices: devices, Codes: codes}
	projects := &androidProjects{}
	live := &fakeEventSubscriber{}
	router := NewRouterWithControl(config.Config{}, discardLogger(), nil, APIDeps{
		HostID: bridge.HostID, Projects: projects, CDC: projects, Events: live,
		Mobile: &controllers.MobileController{Bridge: bridge},
	}, ControlDeps{})
	lan := NewMobileLAN(router, bridge.HostID, 0, discardLogger())
	bridge.LAN = lan
	lan.UseDeviceCredentials(devices, codes)
	port, err := lan.StartLoopback(0)
	if err != nil {
		t.Fatal(err)
	}
	defer lan.Stop(context.Background())
	code, _, err := codes.Issue()
	if err != nil || os.WriteFile(filepath.Join(dir, "pairing"), []byte(code), 0600) != nil {
		t.Fatal("cannot prepare one-time code")
	}
	fmt.Println(port)
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		switch scanner.Text() {
		case "change":
			live.publish(cdc.Event{Seq: projects.seq.Add(1), Type: cdc.EventSessionUpdated, ProjectID: "lab"})
		case "revoked":
			rows := devices.List()
			if len(rows) != 1 {
				t.Fatal("expected one device")
			}
			if ok, err := bridge.RevokeDevice(rows[0].ID); err != nil || !ok {
				t.Fatal("revoke failed")
			}
		case "closed":
			deadline := time.Now().Add(2 * time.Second)
			for live.hasSubscriber() && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if live.hasSubscriber() {
				t.Fatal("leaked subscription")
			}
		default:
			t.Fatal("unexpected fixture command")
		}
		fmt.Println("ok")
	}
}
