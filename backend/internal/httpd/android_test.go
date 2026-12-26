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
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/mobilebridge"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/project"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/session"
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

type androidSessions struct {
	controllers.SessionService
	controllers.TaskGroupStore
}

func (*androidSessions) ListTaskGroups(context.Context, domain.ProjectID) ([]domain.TaskGroup, error) {
	return []domain.TaskGroup{{ProjectID: "lab", ID: "park", Name: "Parks", Revision: 1}}, nil
}

func (s *androidSessions) ListPage(ctx context.Context, filter session.ListFilter) (session.ListPage, error) {
	if filter.ProjectID != "lab" || filter.Active == nil || !*filter.Active || filter.Kind != domain.KindWorker || filter.Limit != 40 {
		return session.ListPage{}, nil
	}
	task, err := s.Get(ctx, "lab-1")
	return session.ListPage{Sessions: []domain.Session{task}}, err
}

func (*androidSessions) Get(_ context.Context, id domain.SessionID) (domain.Session, error) {
	if id != "lab-1" {
		return domain.Session{}, apierr.NotFound("SESSION_NOT_FOUND", "Missing task")
	}
	at := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	return domain.Session{SessionRecord: domain.SessionRecord{
		ID: id, ProjectID: "lab", Kind: domain.KindWorker, Mode: domain.SessionModeChat,
		DisplayName: "Survey creek crossings", Harness: domain.HarnessCodex, TaskGroupID: "park",
		CreatedAt: at, UpdatedAt: at, TaskType: "planning",
	}, Status: domain.StatusIdle, StatusReadiness: "ready", DisplayStatus: "Idle", KanbanColumn: "building"}, nil
}

func (s *androidSessions) TaskAgents(ctx context.Context, id domain.SessionID) ([]domain.Session, error) {
	row, err := s.Get(ctx, id)
	row.ID, row.TaskParentID, row.DisplayName = "lab-2", id, "Field notes"
	return []domain.Session{row}, err
}

func (*androidSessions) ManageTaskAgent(context.Context, domain.SessionID, string, string) (domain.Session, error) {
	panic("read-only fixture")
}

func (*androidSessions) TaskAgentTerminalHistory(context.Context, domain.SessionID) (string, error) {
	panic("read-only fixture")
}

// Run from AndroidTransportTest with private pipes and a temporary directory.
// Only project, group, session and CDC sources are substituted. No public bind,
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
	tasks := &androidSessions{}
	router := NewRouterWithControl(config.Config{}, discardLogger(), nil, APIDeps{
		HostID: bridge.HostID, Projects: projects, Sessions: tasks, TaskGroups: tasks, CDC: projects, Events: live,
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
