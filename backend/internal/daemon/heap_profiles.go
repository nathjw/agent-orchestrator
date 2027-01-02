package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"time"
)

const recentHeapProfiles = 5

// Keep this opt-in local to the daemon. An invalid diagnostic setting must
// not prevent startup or affect CLI commands sharing the environment.
func startHeapProfiles(ctx context.Context, dataDir, raw string, log *slog.Logger) <-chan struct{} {
	if raw == "" {
		return nil
	}
	interval, err := time.ParseDuration(raw)
	if err != nil || interval < time.Minute {
		log.Warn("heap profiling disabled: AO_HEAP_PROFILE_INTERVAL must be a duration of at least 1m")
		return nil
	}
	dir := filepath.Join(dataDir, "heap-profiles")
	log.Info("heap profiling enabled", "interval", interval, "dir", dir)
	done := make(chan struct{})
	go func() {
		defer close(done)
		// Let startup settle before the baseline. Keep it for the whole run
		// so a slow increase remains visible after the other slots wrap.
		timer := time.NewTimer(interval)
		defer timer.Stop()
		slot := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			if ctx.Err() != nil {
				return
			}
			name := "baseline.pprof"
			if slot != 0 {
				name = fmt.Sprintf("heap-%d.pprof", slot)
			}
			if err := writeHeapProfile(dir, name); err != nil {
				log.Warn("write heap profile", "err", err)
			} else {
				log.Info("wrote heap profile", "file", name)
				slot = slot%recentHeapProfiles + 1
			}
			timer.Reset(interval)
		}
	}()
	return done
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
