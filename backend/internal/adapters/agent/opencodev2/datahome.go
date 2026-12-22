package opencodev2

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

const v2DataHomeDirName = "opencode-v2-home"

// V2DataHome returns OpenCode's existing private data home.
func V2DataHome() (string, error) {
	parent := strings.TrimSpace(os.Getenv("XDG_DATA_HOME"))
	if parent != "" && !filepath.IsAbs(parent) {
		return "", fmt.Errorf("opencode: XDG_DATA_HOME must be absolute, got %q", parent)
	}
	if filepath.Base(parent) == v2DataHomeDirName {
		return filepath.Clean(parent), nil
	}
	if parent == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("opencode: resolve absolute user data home: %w", err)
		}
		if !filepath.IsAbs(home) {
			return "", fmt.Errorf("opencode: user data home must be absolute, got %q", home)
		}
		parent = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(parent, v2DataHomeDirName), nil
}

// V2NPMPrefix returns OpenCode's existing private npm prefix.
func V2NPMPrefix() (string, error) {
	home, err := V2DataHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "npm"), nil
}

// V2NPMBinDir is where npm places executables for V2NPMPrefix.
func V2NPMBinDir() (string, error) {
	prefix, err := V2NPMPrefix()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		return prefix, nil
	}
	return filepath.Join(prefix, "bin"), nil
}

// V2InstallerHome returns OpenCode's existing private installer home.
func V2InstallerHome() (string, error) {
	home, err := V2DataHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "installer"), nil
}

// V2InstallerBinDir is where the official installer places executables for
// V2InstallerHome.
func V2InstallerBinDir() (string, error) {
	home, err := V2InstallerHome()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".opencode", "bin"), nil
}

// homebrewDefaultPrefixes are Homebrew's standard install prefixes.
var homebrewDefaultPrefixes = []string{"/opt/homebrew", "/usr/local", "/home/linuxbrew/.linuxbrew"}

// homebrewOptBinaries returns formula's opt link to its opencode executable
// (<prefix>/opt/<formula>/bin/opencode) under the default prefixes and a
// custom one, taken from HOMEBREW_PREFIX or the brew on PATH
// (<prefix>/bin/brew). The opt link exists whether or not the formula is
// linked into <prefix>/bin.
func homebrewOptBinaries() []string {
	if runtime.GOOS == "windows" {
		return nil // Homebrew does not run on Windows.
	}
	var candidates []string
	add := func(prefix string) {
		if prefix == "" || !filepath.IsAbs(prefix) {
			return
		}
		candidate := filepath.ToSlash(filepath.Join(prefix, "opt", "opencode-v2", "bin", "opencode"))
		if !slices.Contains(candidates, candidate) {
			candidates = append(candidates, candidate)
		}
	}
	for _, prefix := range homebrewDefaultPrefixes {
		add(prefix)
	}
	add(strings.TrimSpace(os.Getenv("HOMEBREW_PREFIX")))
	if brew, err := exec.LookPath("brew"); err == nil {
		add(filepath.Dir(filepath.Dir(brew)))
	}
	return candidates
}

// DataHome preserves the XDG data home used by existing sessions.
func DataHome(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return V2DataHome()
}
