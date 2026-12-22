package systeminstall

import (
	"sync"
	"time"
)

// harnessUseWait keeps launch waits below the API request timeout.
const harnessUseWait = 45 * time.Second

func (s *Service) setHarnessChanging(target Target, changing bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changing == nil {
		s.changing = make(map[Target]bool)
	}
	if changing {
		s.changing[target] = true
	} else {
		delete(s.changing, target)
	}
}

// waitForHarnessChange lets a launch that found the harness held by an
// install or update wait for it, up to harnessUseWait,
// instead of failing: no session starts on a binary being replaced, and none
// is refused just because an update happened to be running.
func (s *Service) waitForHarnessChange(target Target, gate *sync.RWMutex) bool {
	s.mu.Lock()
	waiting := s.changing[target]
	s.mu.Unlock()
	if !waiting {
		return false
	}
	deadline := time.Now().Add(harnessUseWait)
	for time.Now().Before(deadline) {
		if gate.TryRLock() {
			return true
		}
		select {
		case <-s.backgroundContext.Done():
			return false
		case <-time.After(250 * time.Millisecond):
		}
	}
	return false
}
