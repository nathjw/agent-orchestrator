package daemon

import (
	"bytes"
	"compress/gzip"
	"context"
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
		if done := startHeapProfiles(t.Context(), dir, raw, slog.New(slog.NewTextHandler(&logs, nil))); done != nil {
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
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := startHeapProfiles(ctx, dataDir, "1m", slog.New(slog.DiscardHandler))
		if done == nil {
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
		cancel()
		<-done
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
