package systeminstall

import (
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestLaunchWaitsForAHarnessChangeInsteadOfFailing(t *testing.T) {
	s := newTestService("windows")
	gate := s.harnessGate(domain.AgentHarness(TargetGemini))
	gate.Lock()
	s.setHarnessChanging(TargetGemini, true)
	go func() {
		time.Sleep(300 * time.Millisecond)
		s.setHarnessChanging(TargetGemini, false)
		gate.Unlock()
	}()
	started := time.Now()
	release, ok := s.TryBeginHarnessUse(domain.AgentHarness(TargetGemini))
	if !ok {
		t.Fatal("launch failed instead of waiting for the update batch")
	}
	release()
	if time.Since(started) < 250*time.Millisecond {
		t.Fatal("launch did not wait for the batch")
	}
}
