package opencodev2

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/binaryutil"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/hookutil"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	aoprocess "github.com/aoagents/agent-orchestrator/backend/internal/process"
)

var versionPattern = regexp.MustCompile(`^(?:opencode\s+)?v?([0-9]+)\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.+-]+)?$`)

var versionProbeTimeout = 10 * time.Second

// IncompatibleVersionError reports that the selected OpenCode executable is
// installed, but its major version is unsupported.
type IncompatibleVersionError struct {
	FoundMajor   int
	FoundVersion string
	Path         string
}

func (e *IncompatibleVersionError) Error() string {
	return fmt.Sprintf("opencode: requires OpenCode 2, but %q reports %s", e.Path, e.FoundVersion)
}

func resolveBinary(ctx context.Context) (string, error) {
	path, _, err := ResolveVersion(ctx, binaryutil.ManagedBinDir())
	return path, err
}

// ResolveVersion returns the executable launch would use and its verified
// version output. Doctor supplies its own managed directory, since it runs
// outside the daemon. All candidates share a single probe deadline.
func ResolveVersion(ctx context.Context, managedBinDir string) (string, string, error) {
	probeCtx, cancel := context.WithTimeout(ctx, versionProbeTimeout)
	defer cancel()
	candidates, err := binaryCandidates(probeCtx, managedBinDir)
	if err != nil {
		return "", "", err
	}
	if len(candidates) == 0 {
		return "", "", fmt.Errorf("opencode: %w", ports.ErrAgentBinaryNotFound)
	}
	var firstErr error
	var mismatchErr error
	for _, candidate := range candidates {
		binary, version, err := probeBinaryMajor(probeCtx, candidate)
		if err == nil {
			return binary, version, nil
		}
		var mismatch *IncompatibleVersionError
		if errors.As(err, &mismatch) && mismatchErr == nil {
			mismatchErr = err
		}
		if probeCtx.Err() != nil {
			return "", "", probeCtx.Err()
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	if mismatchErr != nil {
		return "", "", mismatchErr
	}
	return "", "", firstErr
}

func probeBinaryMajor(ctx context.Context, binary string) (string, string, error) {
	binary, err := filepath.Abs(binary)
	if err != nil {
		return "", "", err
	}
	cmd := aoprocess.CommandContext(ctx, binary, "--version")
	// A wrapper may leave descendants holding stdout open after cancellation.
	cmd.WaitDelay = 100 * time.Millisecond
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", "", fmt.Errorf("opencode: version probe for %q: %w", binary, ctx.Err())
	}
	if err != nil {
		return "", "", fmt.Errorf("opencode: version probe for %q failed: %w", binary, err)
	}
	if err := CheckVersion(binary, string(out)); err != nil {
		return "", "", err
	}
	return binary, strings.TrimSpace(string(out)), nil
}

// CheckVersion validates the output of opencode --version for launch, doctor and managed installs.
func CheckVersion(binary, output string) error {
	version := strings.TrimSpace(output)
	match := versionPattern.FindStringSubmatch(version)
	if match == nil {
		return fmt.Errorf("opencode: cannot determine version of %q", binary)
	}
	found, err := strconv.Atoi(match[1])
	if err != nil {
		return fmt.Errorf("opencode: cannot determine version of %q", binary)
	}
	if found != 2 {
		return &IncompatibleVersionError{
			FoundMajor:   found,
			FoundVersion: version,
			Path:         binary,
		}
	}
	return nil
}

var opencodeUnixPaths = []string{
	"/usr/local/bin/opencode",
	"/opt/homebrew/bin/opencode",
}

func binaryCandidates(ctx context.Context, managedBinDir string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var found []string
	seen := map[string]bool{}
	add := func(path string) {
		if path == "" {
			return
		}
		key := filepath.Clean(path)
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if seen[key] {
			return
		}
		seen[key] = true
		found = append(found, path)
	}

	// AO's managed copy, when there is one, is tried first.
	if managed, ok := binaryutil.ManagedBinaryIn(managedBinDir, "opencode-v2"); ok {
		add(managed)
	}
	names := []string{"opencode"}
	if runtime.GOOS == "windows" {
		names = []string{"opencode.cmd", "opencode.exe", "opencode"}
	}
	for _, name := range names {
		if path, err := exec.LookPath(name); err == nil && filepath.IsAbs(path) {
			add(path)
			break
		}
	}
	// Keep the fallback scan from reintroducing a checkout-local executable
	// rejected by LookPath with exec.ErrDot.
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		for _, name := range names {
			candidate := filepath.Join(dir, name)
			if hookutil.IsExecutableFile(candidate) {
				add(candidate)
				break
			}
		}
	}

	var candidates []string
	if runtime.GOOS == "windows" {
		if appData := os.Getenv("APPDATA"); appData != "" {
			candidates = append(candidates,
				filepath.Join(appData, "npm", "opencode.cmd"),
				filepath.Join(appData, "npm", "opencode.exe"),
			)
		}
		candidates = append(candidates, binaryutil.WindowsPackageManagerBinCandidates("opencode")...)
		if home, err := os.UserHomeDir(); err == nil {
			candidates = append(candidates, filepath.Join(home, ".opencode", "bin", "opencode.exe"))
		}
	} else {
		candidates = append(candidates, opencodeUnixPaths...)
		if home, err := os.UserHomeDir(); err == nil {
			candidates = append(candidates,
				filepath.Join(home, ".npm-global", "bin", "opencode"),
				filepath.Join(home, ".npm", "bin", "opencode"),
				filepath.Join(home, ".local", "bin", "opencode"),
				filepath.Join(home, ".opencode", "bin", "opencode"),
			)
			candidates = append(candidates, binaryutil.UnixPackageManagerBinCandidates(home, "opencode")...)
			nodeManagerCandidates, err := binaryutil.UnixNodeManagerBinCandidates(ctx, home, "opencode")
			if err != nil {
				return nil, err
			}
			candidates = append(candidates, nodeManagerCandidates...)
		}
	}
	if dir, err := V2NPMBinDir(); err == nil {
		if runtime.GOOS == "windows" {
			candidates = append(candidates, filepath.Join(dir, "opencode.cmd"), filepath.Join(dir, "opencode.exe"))
		} else {
			candidates = append(candidates, filepath.Join(dir, "opencode"))
		}
	}
	if runtime.GOOS != "windows" {
		if dir, err := V2InstallerBinDir(); err == nil {
			candidates = append(candidates, filepath.Join(dir, "opencode"))
		}
		candidates = append(candidates, homebrewOptBinaries()...)
	}
	for _, candidate := range candidates {
		if hookutil.IsExecutableFile(candidate) {
			add(candidate)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return found, nil
}
