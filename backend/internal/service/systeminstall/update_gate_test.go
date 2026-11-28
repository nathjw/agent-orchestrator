package systeminstall

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// harnessHeld probes the launch gate without waiting the way a launch does.
func harnessHeld(s *Service, harness domain.AgentHarness) bool {
	gate := s.harnessGate(harness)
	if gate.TryRLock() {
		gate.RUnlock()
		return false
	}
	return true
}

type installCommandRunnerFunc func(context.Context, ports.InstallCommand, io.Writer, io.Writer) error

func (f installCommandRunnerFunc) RunInstall(ctx context.Context, command ports.InstallCommand, stdout, stderr io.Writer) error {
	return f(ctx, command, stdout, stderr)
}

func TestLiveSession(t *testing.T) {
	now := time.Now()
	for _, tt := range []struct {
		name    string
		session domain.SessionRecord
		want    bool
	}{
		{name: "working", session: domain.SessionRecord{Activity: domain.Activity{State: domain.ActivityActive}}, want: true},
		{name: "idle", session: domain.SessionRecord{Activity: domain.Activity{State: domain.ActivityIdle}}, want: true},
		{name: "waiting for input", session: domain.SessionRecord{Activity: domain.Activity{State: domain.ActivityWaitingInput}}, want: true},
		{name: "no signal yet", session: domain.SessionRecord{}, want: true},
		{name: "terminated", session: domain.SessionRecord{IsTerminated: true}, want: false},
		{name: "hibernated", session: domain.SessionRecord{HibernatedAt: &now, Activity: domain.Activity{State: domain.ActivityIdle}}, want: false},
		{name: "exited", session: domain.SessionRecord{Activity: domain.Activity{State: domain.ActivityExited}}, want: false},
		{name: "task preparation", session: domain.SessionRecord{IsTaskPreparation: true}, want: false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := liveSession(tt.session); got != tt.want {
				t.Fatalf("liveSession = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestGeminiUpdateIgnoresArchivedAndExitedSessions(t *testing.T) {
	s := newTestService("windows")
	records := []domain.SessionRecord{
		{ID: "archived", Harness: domain.HarnessGemini, IsTerminated: true, Activity: domain.Activity{State: domain.ActivityIdle}},
		{ID: "exited", Harness: domain.HarnessGemini, Activity: domain.Activity{State: domain.ActivityExited}},
	}
	s.sessions = sessionListerStub{sessions: records}
	if err := s.gateRunningSessions(context.Background(), TargetGemini); err != nil {
		t.Fatalf("archived or exited Gemini session blocked update: %v", err)
	}
	// A live idle process still uses the executable and must be counted.
	s.sessions = sessionListerStub{sessions: append(records,
		domain.SessionRecord{ID: "live", Harness: domain.HarnessGemini, Activity: domain.Activity{State: domain.ActivityIdle}})}
	err := s.gateRunningSessions(context.Background(), TargetGemini)
	var active *HarnessActiveError
	if !errors.As(err, &active) || active.Count() != 1 || !slices.Equal(active.SessionIDs, []domain.SessionID{"live"}) {
		t.Fatalf("update blocker = %v, want only the live Gemini session", err)
	}
}

func harnessMaintenanceService(t *testing.T, sessions []domain.SessionRecord) (*Service, *[]ports.InstallCommand) {
	t.Helper()
	s := newTestService("darwin", "bash", "brew", "npm")
	baseCommands := s.commands
	s.commands = commandRunnerFunc(func(ctx context.Context, argv []string, out, stderr io.Writer) error {
		if argv[0] == "ps" {
			_, err := io.WriteString(out, "1 /usr/local/bin/ao\n")
			return err
		}
		if len(argv) == 3 && argv[0] == "brew" && argv[1] == "--cellar" {
			_, err := io.WriteString(out, "/opt/homebrew/Cellar/"+argv[2]+"\n")
			return err
		}
		return baseCommands.Run(ctx, argv, out, stderr)
	})
	s.sessions = sessionListerStub{sessions: sessions}
	version := "1.2.0"
	s.verifier = harnessVerifierFunc(func(context.Context, Target) (VerifyResult, error) {
		return VerifyResult{ResolvedPath: "/opt/homebrew/Cellar/kimi-code/1.2.0/bin/kimi", Output: version}, nil
	})
	s.ownsInstallation = func(context.Context, string, string, string, bool) (bool, error) { return true, nil }
	var mu sync.Mutex
	var ran []ports.InstallCommand
	s.installCommands = installCommandRunnerFunc(func(_ context.Context, command ports.InstallCommand, _, _ io.Writer) error {
		mu.Lock()
		defer mu.Unlock()
		ran = append(ran, command)
		if command.Argv[1] == "upgrade" {
			version = "1.3.0"
		}
		return nil
	})
	return s, &ran
}

func TestUpdatesRefuseLiveOrStartingSessions(t *testing.T) {
	live := []domain.SessionRecord{{ID: "kimi-1", Harness: domain.AgentHarness(TargetKimi), Activity: domain.Activity{State: domain.ActivityIdle}}}
	for _, tt := range []struct {
		name         string
		sessions     []domain.SessionRecord
		method       string
		wantRun      bool
		wantStarting bool
		starting     bool
	}{
		{name: "no live sessions runs", sessions: nil, method: "homebrew", wantRun: true},
		{name: "homebrew refuses live sessions", sessions: live, method: "homebrew"},
		{name: "unmanaged npm cannot retain live releases", sessions: live, method: "npm"},
		{name: "starting session refuses", sessions: nil, method: "homebrew", starting: true, wantStarting: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := harnessMaintenanceService(t, tt.sessions)
			if tt.method == "npm" {
				// Kimi has no npm method; Gemini's npm update is the blocked case.
				s.sessions = sessionListerStub{sessions: []domain.SessionRecord{{ID: "gemini-1", Harness: domain.AgentHarness(TargetGemini)}}}
			}
			if tt.starting {
				release, ok := s.TryBeginHarnessUse(domain.AgentHarness(TargetKimi))
				if !ok {
					t.Fatal("launch lease rejected")
				}
				defer release()
			}
			target := TargetKimi
			if tt.method == "npm" {
				target = TargetGemini
			}
			_, err := s.StartAgentOperation(context.Background(), target, tt.method, AgentOperationUpdate, "")
			s.workers.Wait()
			if tt.wantRun {
				if err != nil {
					t.Fatalf("update = %v, want it to run", err)
				}
				return
			}
			var active *HarnessActiveError
			if !errors.As(err, &active) || !errors.Is(err, ErrHarnessActive) {
				t.Fatalf("update = %v, want HarnessActiveError matching ErrHarnessActive", err)
			}
			if active.Starting != tt.wantStarting {
				t.Fatalf("error = %+v, want starting=%t", active, tt.wantStarting)
			}
			if !tt.wantStarting && active.Count() != 1 {
				t.Fatalf("count = %d, want 1", active.Count())
			}
		})
	}
}

func TestSleepingSessionsDoNotBlockUpdates(t *testing.T) {
	now := time.Now()
	s, _ := harnessMaintenanceService(t, []domain.SessionRecord{
		{ID: "hibernated", Harness: domain.AgentHarness(TargetKimi), HibernatedAt: &now},
		{ID: "exited", Harness: domain.AgentHarness(TargetKimi), Activity: domain.Activity{State: domain.ActivityExited}},
	})
	if _, err := s.StartAgentOperation(context.Background(), TargetKimi, "homebrew", AgentOperationUpdate, ""); err != nil {
		t.Fatalf("update with only sleeping sessions = %v", err)
	}
	s.workers.Wait()
	waitForStatus(t, s, TargetKimi, StatusSucceeded)
}

func TestReinstallNeverRunsAlongsideSessions(t *testing.T) {
	s, _ := harnessMaintenanceService(t, []domain.SessionRecord{{ID: "kimi-1", Harness: domain.AgentHarness(TargetKimi)}})
	_, err := s.StartAgentOperation(context.Background(), TargetKimi, "homebrew", AgentOperationReinstall, "")
	var active *HarnessActiveError
	if !errors.As(err, &active) {
		t.Fatalf("reinstall alongside sessions = %v, want blocked", err)
	}
}

func TestLaunchesWaitForAnUpdateInsteadOfFailing(t *testing.T) {
	s, _ := harnessMaintenanceService(t, nil)
	started := make(chan struct{})
	finish := make(chan struct{})
	s.installCommands = installCommandRunnerFunc(func(ctx context.Context, command ports.InstallCommand, _, _ io.Writer) error {
		if command.Argv[1] != "upgrade" {
			return nil
		}
		close(started)
		select {
		case <-finish:
		case <-ctx.Done():
		}
		return nil
	})
	if _, err := s.StartAgentOperation(context.Background(), TargetKimi, "homebrew", AgentOperationUpdate, ""); err != nil {
		t.Fatal(err)
	}
	<-started
	if !harnessHeld(s, domain.AgentHarness(TargetKimi)) {
		t.Fatal("a launch could start on a binary being replaced")
	}
	launched := make(chan bool, 1)
	go func() {
		release, ok := s.TryBeginHarnessUse(domain.AgentHarness(TargetKimi))
		if ok {
			release()
		}
		launched <- ok
	}()
	select {
	case <-launched:
		t.Fatal("a launch started during the update")
	case <-time.After(100 * time.Millisecond):
	}
	close(finish)
	select {
	case ok := <-launched:
		if !ok {
			t.Fatal("the launch failed instead of starting once the update ended")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the launch never started after the update")
	}
	s.workers.Wait()
}

func TestInPlaceUpdatesNeverRewriteLiveProcesses(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			s := newTestService(goos)
			s.sessions = sessionListerStub{sessions: []domain.SessionRecord{{ID: "codex-1", Harness: domain.HarnessCodex}}}
			err := s.gateRunningSessions(context.Background(), TargetCodex)
			var active *HarnessActiveError
			if !errors.As(err, &active) {
				t.Fatalf("in-place update can remove files a live process needs: %v", err)
			}
			// Once no process uses the executable, ordinary in-place updates remain valid.
			s.sessions = sessionListerStub{}
			if err := s.gateRunningSessions(context.Background(), TargetCodex); err != nil {
				t.Fatal(err)
			}
		})
	}
}
