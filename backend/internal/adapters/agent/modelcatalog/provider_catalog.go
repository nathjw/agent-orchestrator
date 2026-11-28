package modelcatalog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// These are native catalog snapshots, not credentials. Supplement auth-filtered
// CLI output without making authenticated requests or inventing provider names.
// Missing/unsupported snapshots leave the CLI result intact.
const providerCatalogReadLimit = 32 << 20

// hasLocalProviderCatalog reports whether localProviderCatalog reads a native
// provider cache for agentID.
func hasLocalProviderCatalog(agentID string) bool {
	switch agentID {
	case "opencode":
		return true
	}
	return false
}

// listsRunnableModels reports an agent whose model command lists only the
// models it can run now, while its provider cache names every model it knows.
func listsRunnableModels(agentID string) bool {
	switch agentID {
	case "opencode":
		return true
	}
	return false
}

func localProviderCatalog(ctx context.Context, agentID, binary, workingDir string, env map[string]string) ports.AgentModelCatalog {
	var result ports.AgentModelCatalog
	switch agentID {
	case "opencode":
		if raw, err := readProviderCatalog(providerCachePath(agentID, env)); err == nil {
			result = parseProviderSnapshot(raw)
		}

	}
	return result
}

func providerCachePath(agentID string, env map[string]string) string {
	name := map[string]string{"opencode": "opencode"}[agentID]
	if name == "" {
		return ""
	}
	root := envValue(env, "XDG_CACHE_HOME")
	if root == "" {
		root = filepath.Join(catalogHome(env), ".cache")
	}
	return filepath.Join(root, name, "models.json")
}

func catalogHome(env map[string]string) string {
	if home := envValue(env, "HOME"); home != "" {
		return home
	}
	home, _ := os.UserHomeDir()
	return home
}

func readProviderCatalog(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	raw, err := io.ReadAll(io.LimitReader(file, providerCatalogReadLimit+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > providerCatalogReadLimit {
		return nil, io.ErrShortBuffer
	}
	return raw, nil
}

// The models.dev cache keys its records by provider.
// Decode only model metadata; apiKey, headers, URLs and other config stay local.
func parseProviderSnapshot(raw []byte) ports.AgentModelCatalog {
	var providers map[string]struct {
		Models json.RawMessage `json:"models"`
	}
	var result ports.AgentModelCatalog
	if json.Unmarshal(raw, &providers) != nil {
		return result
	}
	for provider, entry := range providers {
		if strings.TrimSpace(provider) == "" {
			continue
		}
		result.Providers = append(result.Providers, provider)
		result.Models = append(result.Models, parseProviderModelRecords(entry.Models, provider)...)
	}
	sort.Strings(result.Providers)
	return result
}

func parseProviderModelRecords(raw []byte, provider string) []ports.AgentModelInfo {
	var records []map[string]any
	if json.Unmarshal(raw, &records) != nil {
		var keyed map[string]map[string]any
		if json.Unmarshal(raw, &keyed) != nil {
			return nil
		}
		records = make([]map[string]any, 0, len(keyed))
		for id, record := range keyed {
			if record == nil {
				continue
			}
			if firstString(record, "id") == "" {
				record["id"] = id
			}
			records = append(records, record)
		}
	}
	models := make([]ports.AgentModelInfo, 0, len(records))
	for _, record := range records {
		id := firstString(record, "id")
		if id == "" {
			continue
		}
		modelProvider := provider
		if modelProvider == "" {
			modelProvider = firstString(record, "provider")
		}
		if modelProvider == "" {
			continue
		}
		label := firstString(record, "name", "label")
		if label == "" {
			label = id
		}
		// These native catalogs store unqualified model IDs, including org/model.
		models = append(models, ports.AgentModelInfo{ID: modelProvider + "/" + id, Label: label, Provider: modelProvider,
			ContextWindow: catalogContextWindow(record), Inputs: catalogInputs(record)})
	}
	return models
}

func providerCatalogFingerprint(agentID string, env map[string]string) string {
	var paths []string
	switch agentID {
	case "opencode":
		paths = []string{providerCachePath(agentID, env)}

	}
	var stamp strings.Builder
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil {
			_, _ = fmt.Fprintf(&stamp, ";%s:%d:%d", path, info.Size(), info.ModTime().UnixNano())
		}
	}
	return stamp.String()
}

// Preserve explicit JSON provider containers even when their model array is empty.
func reportedJSONProviders(raw []byte) []string {
	var root any
	if json.Unmarshal(raw, &root) != nil {
		return nil
	}
	found := map[string]bool{}
	var walk func(any, bool)
	walk = func(value any, inProviders bool) {
		switch node := value.(type) {
		case []any:
			for _, child := range node {
				walk(child, inProviders)
			}
		case map[string]any:
			_, hasModels := node["models"]
			if hasModels || inProviders {
				if id := firstString(node, "provider", "providerId", "provider_id", "id"); id != "" {
					found[id] = true
				}
			}
			for key, child := range node {
				walk(child, key == "providers")
			}
		}
	}
	walk(root, false)
	providers := make([]string, 0, len(found))
	for id := range found {
		providers = append(providers, id)
	}
	sort.Strings(providers)
	return providers
}
