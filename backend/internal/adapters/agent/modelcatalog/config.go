package modelcatalog

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

const modelConfigReadLimit = 2 << 20

type configParser func([]byte) ([]ports.AgentModelInfo, error)

func hasConfigDiscoverySource(agentID string) bool {
	switch agentID {
	case "qwen":
		return true
	default:
		return false
	}
}

func discoverConfigCatalog(agentID, workingDir string, env map[string]string) (ports.AgentModelCatalog, error) {
	base := Base(agentID)
	parser := configModelParser(agentID, env)
	if parser == nil {
		return base, fmt.Errorf("%s has no configuration model parser", agentID)
	}
	var models []ports.AgentModelInfo
	var found bool
	for _, path := range modelConfigPaths(agentID, workingDir, env) {
		raw, err := readModelConfig(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return base, fmt.Errorf("%s model discovery read %s: %w", agentID, path, err)
		}
		found = true
		parsed, err := parser(raw)
		if err != nil {
			return base, fmt.Errorf("%s model discovery parse %s: %w", agentID, path, err)
		}
		models = append(models, parsed...)
	}
	if !found {
		return base, fmt.Errorf("%s model configuration was not found", agentID)
	}
	models = normalize(models)
	if len(models) == 0 {
		return base, fmt.Errorf("%s model configuration returned no models", agentID)
	}
	base.Models = models
	base.SelectionMode = ports.ModelSelectionCatalog
	base.Source = "config"
	return base, nil
}

func configModelParser(agentID string, env map[string]string) configParser {
	switch agentID {
	case "qwen":
		return parseQwenModels

	default:
		return nil
	}
}

func modelConfigPaths(agentID, workingDir string, env map[string]string) []string {
	home, _ := os.UserHomeDir()
	var paths []string
	switch agentID {
	case "qwen":
		if root := qwenConfigHome(home, env); root != "" {
			paths = append(paths, filepath.Join(root, "settings.json"))
		}
		if workingDir != "" {
			paths = append(paths, filepath.Join(workingDir, ".qwen", "settings.json"))
		}

	case "deepseek-harness":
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

	}
	return paths
}

func qwenConfigHome(home string, env map[string]string) string {
	root := strings.TrimSpace(env["QWEN_HOME"])
	if root == "" {
		root = strings.TrimSpace(os.Getenv("QWEN_HOME"))
	}
	if root == "" {
		if home == "" {
			return ""
		}
		return filepath.Join(home, ".qwen")
	}
	if root == "~" {
		return home
	}
	if strings.HasPrefix(root, "~/") {
		return filepath.Join(home, strings.TrimPrefix(root, "~/"))
	}
	return root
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

func configDiscoveryFingerprint(agentID, workingDir string, env map[string]string) string {
	if !hasConfigDiscoverySource(agentID) {
		return ""
	}
	return fingerprintConfigPaths(modelConfigPaths(agentID, workingDir, env))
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

func parseQwenModels(raw []byte) ([]ports.AgentModelInfo, error) {
	var config struct {
		ModelProviders map[string][]struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"modelProviders"`
		Model struct {
			Name string `json:"name"`
		} `json:"model"`
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		return nil, err
	}
	var models []ports.AgentModelInfo
	for provider, configured := range config.ModelProviders {
		for _, item := range configured {
			id := strings.TrimSpace(item.ID)
			if id == "" {
				continue
			}
			label := strings.TrimSpace(item.Name)
			if label == "" {
				label = id
			}
			models = append(models, ports.AgentModelInfo{
				ID: id, Label: label, Provider: provider,
				IsDefault: strings.EqualFold(id, strings.TrimSpace(config.Model.Name)),
			})
		}
	}
	return normalize(models), nil
}
