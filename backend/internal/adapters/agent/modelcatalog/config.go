package modelcatalog

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const modelConfigReadLimit = 2 << 20

func deepseekConfigPaths(env map[string]string) []string {
	home, _ := os.UserHomeDir()
	var paths []string
	// DeepSeek Harness's catalog comes from a live `dsh --profile acp`
	// session, and the profile decides the model route, so the profile's own
	// files and home-wide overlays influence discovery. Without them the
	// fingerprint would be the dsh binary alone, and a route changed in the
	// web setup flow would leave the day's cached choices in place —
	// including choices the new session rejects.
	if root := deepseekProfileDir(home, env); root != "" {
		for _, name := range [...]string{"cordis.yml", "cordis.patch.yml", "package.json"} {
			paths = append(paths, filepath.Join(root, name))
		}
		harnessHome := filepath.Dir(filepath.Dir(root))
		paths = append(paths, filepath.Join(harnessHome, "cordis.patch.yml"), filepath.Join(harnessHome, ".env"))
	}
	return paths
}

// deepseekProfileDir resolves the ACP profile directory, honouring DSH_HOME the
// way DeepSeek Harness itself does (its home-paths package falls back to ~/.dsh).
func deepseekProfileDir(home string, env map[string]string) string {
	root := strings.TrimSpace(env["DSH_HOME"])
	if root == "" {
		if home == "" {
			return ""
		}
		root = filepath.Join(home, ".dsh")
	}
	return filepath.Join(root, "profiles", "acp")
}

func readModelConfig(path string) ([]byte, error) {
	file, err := os.Open(path) //nolint:gosec // paths are fixed agent configuration locations
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	raw, err := io.ReadAll(io.LimitReader(file, modelConfigReadLimit+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > modelConfigReadLimit {
		return nil, fmt.Errorf("configuration exceeds %d bytes", modelConfigReadLimit)
	}
	return raw, nil
}

// fingerprintConfigPaths hashes the contents of the configuration a discovery
// consults, so an edit to any of it invalidates the cached catalog. A path that
// does not exist contributes nothing, keeping the fingerprint stable until one
// appears.
func fingerprintConfigPaths(paths []string) string {
	hash := sha256.New()
	for _, path := range paths {
		raw, err := readModelConfig(path)
		if err != nil {
			continue
		}
		_, _ = hash.Write([]byte(path))
		_, _ = hash.Write([]byte{0})
		_, _ = hash.Write(raw)
		_, _ = hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil)[:8])
}
