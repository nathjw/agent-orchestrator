package daemon

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"sync"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
)

const recentHeapProfiles = 5

// Serialize CLI and environment captures so they cannot overwrite each
// other's baseline. No timer or goroutine is needed while disabled.
type heapProfiler struct {
	dir string
	log *slog.Logger

	mu          sync.Mutex
	timer       *time.Timer
	interval    time.Duration
	nextAllowed time.Time
	owner       string
	status      controllers.HeapProfileStatus
	closed      bool
}

func newHeapProfiler(dataDir, raw string, log *slog.Logger) *heapProfiler {
	p := &heapProfiler{dir: filepath.Join(dataDir, "heap-profiles"), log: log}
	p.status.State = "idle"
	if raw == "" {
		return p
	}
	interval, err := time.ParseDuration(raw)
	if err != nil || interval < time.Minute {
		log.Warn("heap profiling disabled: AO_HEAP_PROFILE_INTERVAL must be a duration of at least 1m")
		return p
	}
	log.Info("heap profiling enabled", "interval", interval, "dir", p.dir)
	p.interval = interval
	p.status = controllers.HeapProfileStatus{State: "running", Source: "environment", Interval: interval.String()}
	p.mu.Lock()
	p.scheduleLocked()
	p.mu.Unlock()
	return p
}

func (p *heapProfiler) Status() controllers.HeapProfileStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.status
}

func (p *heapProfiler) Start(owner string) (controllers.HeapProfileStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return p.status, apierr.Unavailable("HEAP_UNAVAILABLE", "The daemon is shutting down")
	}
	if p.timer != nil {
		return p.status, apierr.Conflict("HEAP_ACTIVE", "A heap capture is already running", nil)
	}
	if time.Now().Before(p.nextAllowed) {
		return p.status, apierr.TooManyRequests("HEAP_COOLDOWN", "Allow at least one minute between heap captures")
	}
	p.owner = owner
	p.interval = time.Minute
	p.status = controllers.HeapProfileStatus{State: "running", Source: "cli", Interval: p.interval.String()}
	p.captureLocked()
	if p.status.State == "failed" {
		return p.status, apierr.Unavailable("HEAP_WRITE_FAILED", "Could not save the heap profile. Check the daemon log")
	}
	return p.status, nil
}

func (p *heapProfiler) Stop(owner string) (controllers.HeapProfileStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.status.Source == "environment" {
		return p.status, apierr.Conflict("HEAP_CONFIGURED", "Heap profiling is configured in the service environment", nil)
	}
	if p.timer != nil && owner != "" && owner != p.owner {
		return p.status, apierr.Forbidden("HEAP_OWNER", "Another session owns this capture")
	}
	p.stopLocked()
	return p.status, nil
}

func (p *heapProfiler) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	p.stopLocked()
}

func (p *heapProfiler) stopLocked() {
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
		p.status.State = "stopped"
	}
}

func (p *heapProfiler) scheduleLocked() {
	// Stop may race an already fired timer. Only the current timer can
	// write a file, even if a new capture started before we got the lock.
	var timer *time.Timer
	timer = time.AfterFunc(p.interval, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.timer == timer {
			p.timer = nil
			p.captureLocked()
		}
	})
	p.timer = timer
}

func (p *heapProfiler) captureLocked() {
	name := "baseline.pprof"
	if p.status.Samples > 0 {
		name = fmt.Sprintf("heap-%d.pprof", (p.status.Samples-1)%recentHeapProfiles+1)
	}
	err := writeHeapProfile(p.dir, name)
	p.nextAllowed = time.Now().Add(time.Minute)
	if err != nil {
		p.log.Warn("write heap profile", "err", err)
		if p.status.Source == "cli" {
			p.status.State = "failed"
			return
		}
	} else {
		p.log.Info("wrote heap profile", "file", name)
		p.status.Samples++
		p.status.Latest = name
		if p.status.Source == "cli" && p.status.Samples == recentHeapProfiles+1 {
			p.status.State = "complete"
			return
		}
	}
	p.scheduleLocked()
}

func writeHeapProfile(dir, name string) error {
	if err := prepareLocalStateDirectory(dir); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".heap-*.tmp")
	if err != nil {
		return err
	}
	// Never truncate the preceding sample or follow a link at its path.
	defer func() { _ = os.Remove(f.Name()) }()
	runtime.GC()
	writeErr := pprof.WriteHeapProfile(f)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}
