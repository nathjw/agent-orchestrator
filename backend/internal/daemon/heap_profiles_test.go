package daemon

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/synctest"
	"time"
)

func TestHeapProfilesDisabled(t *testing.T) {
	dir := t.TempDir()
	for _, raw := range []string{"", "invalid", "-1m", "0s", "59s"} {
		var logs bytes.Buffer
		if p := newHeapProfiler(dir, raw, slog.New(slog.NewTextHandler(&logs, nil))); p.Status().State != "idle" {
			t.Fatalf("profiling started for %q", raw)
		}
		if (raw == "") != (logs.Len() == 0) {
			t.Errorf("unexpected diagnostic for %q: %s", raw, logs.String())
		}
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("disabled profiling touched the data directory: %v, %v", files, err)
	}
}

func TestHeapProfilesRotateAfterBaseline(t *testing.T) {
	dataDir := t.TempDir()
	dir := filepath.Join(dataDir, "heap-profiles")
	synctest.Test(t, func(t *testing.T) {
		p := newHeapProfiler(dataDir, "1m", slog.New(slog.DiscardHandler))
		defer p.close()
		if p.Status().Source != "environment" {
			t.Fatal("profiling did not start")
		}
		synctest.Wait()
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("profiling started before the first interval: %v", err)
		}
		tick := func() {
			time.Sleep(time.Minute) // simulated by synctest
			synctest.Wait()
		}
		tick()
		baseline := filepath.Join(dir, "baseline.pprof")
		first, err := os.ReadFile(baseline)
		if err != nil {
			t.Fatal(err)
		}
		for range recentHeapProfiles {
			tick()
		}
		// Mark the slot due for replacement. All slots should contain
		// complete heap profiles after the next tick.
		oldest := filepath.Join(dir, "heap-1.pprof")
		if err := os.WriteFile(oldest, []byte("oldest"), 0o600); err != nil {
			t.Fatal(err)
		}
		tick()
		p.close()
		if got, err := os.ReadFile(baseline); err != nil || !bytes.Equal(first, got) {
			t.Fatalf("baseline changed during rotation: %v", err)
		}
	})
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Fatalf("profile directory mode = %v", info.Mode())
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1+recentHeapProfiles {
		t.Fatalf("unexpected profiles: %v, %v", files, err)
	}
	for _, file := range files {
		info, err := file.Info()
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Fatalf("profile mode = %v", info.Mode())
		}
		data, err := os.ReadFile(filepath.Join(dir, file.Name()))
		if err != nil {
			t.Fatal(err)
		}
		z, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		profile, err := io.ReadAll(z)
		_ = z.Close()
		if err != nil || !bytes.Contains(profile, []byte("inuse_space")) {
			t.Fatalf("invalid heap profile %s: %v", file.Name(), err)
		}
	}
}

func TestHeapProfileFailedRenameCleansTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "baseline.pprof"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeHeapProfile(dir, "baseline.pprof"); err == nil {
		t.Fatal("expected rename over a directory to fail")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 || !files[0].IsDir() {
		t.Fatalf("unexpected files after failed rename: %v, %v", files, err)
	}
}

func TestHeapProfileRejectsLinkedDirectory(t *testing.T) {
	target := t.TempDir()
	dir := filepath.Join(t.TempDir(), "heap-profiles")
	if err := os.Symlink(target, dir); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks unavailable: %v", err)
		}
		t.Fatal(err)
	}
	if err := writeHeapProfile(dir, "baseline.pprof"); err == nil {
		t.Fatal("profile followed a symlink")
	}
	if files, err := os.ReadDir(target); err != nil || len(files) != 0 {
		t.Fatalf("unexpected files in symlink target: %v, %v", files, err)
	}
}

func TestHeapProfileCLICompletesAndRespectsOwner(t *testing.T) {
	dataDir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		p := newHeapProfiler(dataDir, "", slog.New(slog.DiscardHandler))
		defer p.close()
		status, err := p.Start("lead")
		if err != nil || status.Source != "cli" || status.State != "running" || status.Samples != 1 || status.Latest != "baseline.pprof" {
			t.Fatal(status, err)
		}
		if _, err := p.Start("lead"); err == nil {
			t.Fatal("concurrent start overwrote the baseline")
		}
		if _, err := p.Stop("other"); err == nil {
			t.Fatal("another session stopped the capture")
		}
		if status, err := p.Stop("lead"); err != nil || status.State != "stopped" {
			t.Fatal(status, err)
		}
		if _, err := p.Start("lead"); err == nil {
			t.Fatal("restart bypassed cooldown")
		}
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if p.Status().Samples != 1 {
			t.Fatal("captured after cancellation")
		}
		if _, err := p.Start("lead"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if s := p.Status(); s.State != "complete" || s.Samples != 6 || s.Latest != "heap-5.pprof" {
			t.Fatal(s)
		}
		if _, err := p.Start("lead"); err != nil {
			t.Fatal(err)
		}
		p.close()
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if s := p.Status(); s.Samples != 1 || s.State != "stopped" {
			t.Fatal(s)
		}
		if _, err := p.Start("lead"); err == nil {
			t.Fatal("started after shutdown")
		}
	})
}

func TestHeapProfileCLILeavesOperatorScheduleAlone(t *testing.T) {
	p := newHeapProfiler(t.TempDir(), "5m", slog.New(slog.DiscardHandler))
	defer p.close()
	if _, err := p.Start("lead"); err == nil {
		t.Fatal("overrode configured environment interval")
	}
	if _, err := p.Stop(""); err == nil {
		t.Fatal("disabled configured profiling")
	}
	if s := p.Status(); s.Source != "environment" || s.State != "running" || s.Interval != "5m0s" {
		t.Fatal(s)
	}
}
