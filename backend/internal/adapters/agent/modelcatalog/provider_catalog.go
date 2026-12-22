package modelcatalog

import (
	"encoding/json"
	"sort"
)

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
