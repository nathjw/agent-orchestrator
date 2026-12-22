package opencodev2

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/binaryutil"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func versionBinary(t *testing.T, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	isolateVersionResolver(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "opencode")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	return path
}

// Keep system Homebrew binaries out of tests that require only their fixture.
func isolateVersionResolver(t *testing.T) {
	t.Helper()
	oldPaths, oldPrefixes := opencodeUnixPaths, homebrewDefaultPrefixes
	opencodeUnixPaths, homebrewDefaultPrefixes = nil, nil
	t.Cleanup(func() { opencodeUnixPaths, homebrewDefaultPrefixes = oldPaths, oldPrefixes })
	t.Setenv("HOMEBREW_PREFIX", "")
}

func TestResolveBinary(t *testing.T) {
	isolateVersionResolver(t)
	for _, tc := range []struct {
		name, output, wantErr string
		wantFoundMajor        int
	}{
		{"v2", "2.0.0", "", 0},
		{"prerelease", "2.0.0-beta.3", "", 0},
		{"label", "opencode 2.1.0", "", 0},
		{"v2 rejects v1", "1.18.33", "requires OpenCode 2", 1},
		{"malformed", "development", "version", 0},
		{"unrelated numbers", "error 2.0.0 failed", "version", 0},
		{"empty", "", "version", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binary := versionBinary(t, "[ \"$1\" = --version ] || exit 99\nprintf '%s\\n' '"+tc.output+"'\n")
			got, err := resolveBinary(context.Background())
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) || got != "" {
					t.Fatalf("resolve = (%q, %v), want %q error and no binary", got, err, tc.wantErr)
				}
				if errors.Is(err, ports.ErrAgentBinaryNotFound) {
					t.Fatal("installed incompatible binary reported as missing")
				}
				if tc.wantFoundMajor != 0 {
					var incompatible *IncompatibleVersionError
					if !errors.As(err, &incompatible) {
						t.Fatalf("error type = %T, want *IncompatibleVersionError", err)
					}
					if incompatible.FoundMajor != tc.wantFoundMajor || incompatible.FoundVersion != tc.output || incompatible.Path != binary {
						t.Fatalf("incompatible version error = %#v, want found=%d version=%q path=%q", incompatible, tc.wantFoundMajor, tc.output, binary)
					}
					for _, detail := range []string{binary, tc.output} {
						if !strings.Contains(err.Error(), detail) {
							t.Fatalf("error = %q, want actionable detail %q", err, detail)
						}
					}
				}
				return
			}
			if err != nil || got != binary {
				t.Fatalf("resolve = (%q, %v), want %q", got, err, binary)
			}
		})
	}
}

func TestResolveBinaryBoundedAndCanceled(t *testing.T) {
	isolateVersionResolver(t)
	for _, canceled := range []bool{false, true} {
		t.Run(map[bool]string{false: "timeout", true: "canceled"}[canceled], func(t *testing.T) {
			versionBinary(t, "exec /bin/sleep 30\n")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if canceled {
				cancel()
			}
			started := time.Now()
			_, err := resolveBinary(ctx)
			want := context.DeadlineExceeded
			if canceled {
				want = context.Canceled
			}
			if !errors.Is(err, want) {
				t.Fatalf("error = %v, want %v", err, want)
			}
			if time.Since(started) > 12*time.Second {
				t.Fatal("version probe was not bounded")
			}
		})
	}
}

func TestResolveBinaryAcceptsSlowShim(t *testing.T) {
	isolateVersionResolver(t)
	dir := t.TempDir()
	name, body := "opencode", "#!/bin/sh\nsleep 4\nprintf '2.0.0\\n'\n"
	if runtime.GOOS == "windows" {
		name = "opencode.cmd"
		body = "@echo off\r\nping -n 5 127.0.0.1 >nul\r\necho 2.0.0\r\n"
	}
	binary := filepath.Join(dir, name)
	if err := os.WriteFile(binary, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	got, err := resolveBinary(context.Background())
	if err != nil || got != binary {
		t.Fatalf("resolve slow shim = (%q, %v), want %q", got, err, binary)
	}
}

func TestResolveBinaryMissing(t *testing.T) {
	isolateVersionResolver(t)
	if runtime.GOOS == "windows" {
		t.Skip("Unix resolver paths")
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("VOLTA_HOME", t.TempDir())
	t.Setenv("FNM_DIR", t.TempDir())
	isolateVersionResolver(t)
	_, err := resolveBinary(context.Background())
	if !errors.Is(err, ports.ErrAgentBinaryNotFound) {
		t.Fatalf("error = %v, want missing binary", err)
	}
}

func TestResolveBinaryPicksMatchingBinaryFromSeveralOnPath(t *testing.T) {
	isolateVersionResolver(t)
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	first, second := t.TempDir(), t.TempDir()
	for dir, version := range map[string]string{first: "2.0.20", second: "1.18.30"} {
		script := "#!/bin/sh\nprintf '%s\n' '" + version + "'\n"
		if err := os.WriteFile(filepath.Join(dir, "opencode"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", first+string(os.PathListSeparator)+second)
	want := filepath.Join(first, "opencode")
	got, err := resolveBinary(t.Context())
	if err != nil || got != want {
		t.Fatalf("resolved (%q, %v), want %q", got, err, want)
	}
}

func TestResolveVersionSkipsRelativePathEntry(t *testing.T) {
	installed := versionBinary(t, "echo 2.1.0\n")
	t.Chdir(t.TempDir())
	if err := os.Mkdir("bin", 0o700); err != nil {
		t.Fatal(err)
	}
	local := "#!/bin/sh\n: > probed\necho 2.0.0\n"
	if err := os.WriteFile(filepath.Join("bin", "opencode"), []byte(local), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "./bin"+string(os.PathListSeparator)+filepath.Dir(installed))

	path, version, err := ResolveVersion(t.Context(), "")
	if _, statErr := os.Stat("probed"); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("relative PATH candidate was probed or marker check failed: %v", statErr)
	}
	if err != nil || path != installed || version != "2.1.0" {
		t.Fatalf("ResolveVersion = %q, %q, %v; want %q, 2.1.0", path, version, err, installed)
	}
}

func TestResolveBinaryPrefersMismatchOverEarlierProbeFailure(t *testing.T) {
	isolateVersionResolver(t)
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	broken, mismatch := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, "opencode"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mismatch, "opencode"), []byte("#!/bin/sh\nprintf '1.18.33\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", broken+string(os.PathListSeparator)+mismatch)
	_, err := resolveBinary(context.Background())
	var incompatible *IncompatibleVersionError
	if !errors.As(err, &incompatible) || incompatible.Path != filepath.Join(mismatch, "opencode") {
		t.Fatalf("error = %#v, want mismatch from later candidate", err)
	}
}

func TestResolveBinarySharesOneProbeDeadline(t *testing.T) {
	isolateVersionResolver(t)
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	oldTimeout := versionProbeTimeout
	versionProbeTimeout = 150 * time.Millisecond
	t.Cleanup(func() { versionProbeTimeout = oldTimeout })
	first, second := t.TempDir(), t.TempDir()
	for _, dir := range []string{first, second} {
		if err := os.WriteFile(filepath.Join(dir, "opencode"), []byte("#!/bin/sh\n/bin/sleep 0.1\nprintf 'development\\n'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", first+string(os.PathListSeparator)+second)
	if _, err := resolveBinary(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want one overall deadline", err)
	}
}

func TestResolveBinaryReturnsCancellationOverEarlierMismatch(t *testing.T) {
	isolateVersionResolver(t)
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	first, second := t.TempDir(), t.TempDir()
	firstRan, secondRan := filepath.Join(t.TempDir(), "first"), filepath.Join(t.TempDir(), "second")
	if err := os.WriteFile(filepath.Join(first, "opencode"), []byte("#!/bin/sh\nprintf hit > '"+firstRan+"'\nprintf '1.18.33\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(second, "opencode"), []byte("#!/bin/sh\nprintf hit > '"+secondRan+"'\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", first+string(os.PathListSeparator)+second)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("VOLTA_HOME", t.TempDir())
	t.Setenv("FNM_DIR", t.TempDir())

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	finished := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		<-finished
	})
	go func() {
		defer close(finished)
		_, err := resolveBinary(ctx)
		done <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(secondRan); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second candidate was not probed")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	err := <-done
	if _, statErr := os.Stat(firstRan); statErr != nil {
		t.Fatalf("first candidate was not probed: %v", statErr)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want cancellation instead of earlier mismatch", err)
	}
}

func TestV2HomebrewCandidatesIncludeCustomPrefix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Homebrew does not run on Windows")
	}
	prefix := filepath.Join(t.TempDir(), "brew")
	t.Setenv("HOMEBREW_PREFIX", prefix)
	want := filepath.ToSlash(filepath.Join(prefix, "opt", "opencode-v2", "bin", "opencode"))
	candidates := homebrewOptBinaries()
	if !slices.Contains(candidates, want) {
		t.Fatalf("candidates = %v, want %s", candidates, want)
	}
}

func TestResolveExistingOpenCodeInstallations(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixtures")
	}
	isolateVersionResolver(t)
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("PATH", root)
	t.Setenv("XDG_DATA_HOME", root)
	home := filepath.Join(root, "opencode-v2-home")
	managed := filepath.Join(root, "managed", "bin")
	binaryutil.SetManagedBinDir(managed)
	t.Cleanup(func() { binaryutil.SetManagedBinDir("") })
	for _, path := range []string{
		filepath.Join(home, "installer", ".opencode", "bin", "opencode"),
		filepath.Join(home, "npm", "bin", "opencode"),
		filepath.Join(managed, "opencode-v2"),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho 2.0.1\n"), 0755); err != nil {
			t.Fatal(err)
		}
		if got, err := New().ResolveBinary(t.Context()); err != nil || got != path {
			t.Fatalf("resolve = %q, %v, want %q", got, err, path)
		}
	}
}

func TestResolveVersionFindsPrivateNPM(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixtures")
	}
	isolateVersionResolver(t)
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("PATH", root)
	t.Setenv("XDG_DATA_HOME", root)
	private := filepath.Join(root, "opencode-v2-home", "npm", "bin", "opencode")
	if err := os.MkdirAll(filepath.Dir(private), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(private, []byte("#!/bin/sh\necho 2.1.0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	checkPrivate := func() {
		t.Helper()
		path, version, err := ResolveVersion(t.Context(), "")
		if err != nil || path != private || version != "2.1.0" {
			t.Fatalf("ResolveVersion = %q, %q, %v; want private OpenCode 2.1.0", path, version, err)
		}
	}
	checkPrivate()
	if err := os.WriteFile(filepath.Join(root, "opencode"), []byte("#!/bin/sh\necho 1.2.3\n"), 0755); err != nil {
		t.Fatal(err)
	}
	checkPrivate()
}
