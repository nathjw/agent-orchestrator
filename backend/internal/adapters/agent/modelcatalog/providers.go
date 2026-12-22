package modelcatalog

import (
	"os"
	"sort"
	"strings"
)

// configuredProviders is advisory evidence, never an auth verdict or a filter.
// Missing/unsupported stores and unresolved key commands leave status unknown.
func configuredProviders(agentID string, env map[string]string) []string {
	if agentID != "opencode-v2" {
		return nil
	}
	value := func(name string) string {
		if v, ok := env[name]; ok {
			return strings.TrimSpace(v)
		}
		return strings.TrimSpace(os.Getenv(name))
	}
	found := map[string]bool{}
	if value("OPENCODE_API_KEY") != "" {
		found["opencode"] = true
	}
	if value("COHERE_API_KEY") != "" {
		found["cohere"] = true
	}
	// These are OpenCode provider identifiers. Do not
	// infer an environment mapping for arbitrary/custom provider names.
	for provider, names := range map[string][]string{
		"anthropic": {"ANTHROPIC_API_KEY"}, "openai": {"OPENAI_API_KEY"},
		"google": {"GOOGLE_API_KEY"}, "groq": {"GROQ_API_KEY"},
		"xai": {"XAI_API_KEY"}, "openrouter": {"OPENROUTER_API_KEY"},
		"mistral": {"MISTRAL_API_KEY"}, "deepseek": {"DEEPSEEK_API_KEY"},
	} {
		for _, name := range names {
			if value(name) != "" {
				found[provider] = true
			}
		}
	}
	providers := make([]string, 0, len(found))
	for provider := range found {
		providers = append(providers, provider)
	}
	sort.Strings(providers)
	return providers
}

func uniqueProviders(providers []string) []string {
	if len(providers) == 0 {
		return providers
	}
	seen := make(map[string]bool, len(providers))
	out := providers[:0]
	for _, provider := range providers {
		if !seen[provider] {
			seen[provider] = true
			out = append(out, provider)
		}
	}
	return out
}
