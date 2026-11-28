// Package pricing normalizes provider identity and reported usage service tiers.
package pricing

import (
	"strings"
)

// CanonicalProviderID normalizes a reported usage provider.
func CanonicalProviderID(raw string) string {
	providerID := strings.ToLower(strings.TrimSpace(raw))
	if alias, ok := providerAliases[providerID]; ok {
		return alias
	}
	return providerID
}

var providerAliases = map[string]string{
	"z.ai":                   "zai",
	"google":                 "gemini",
	"google-gemini":          "gemini",
	"google_gemini":          "gemini",
	"google-vertex":          "vertex_ai",
	"google_vertex":          "vertex_ai",
	"vertex":                 "vertex_ai",
	"vertex-ai":              "vertex_ai",
	"vertexai":               "vertex_ai",
	"gcp_vertex_ai":          "vertex_ai",
	"amazon-bedrock":         "bedrock",
	"amazon_bedrock":         "bedrock",
	"aws-bedrock":            "bedrock",
	"aws_bedrock":            "bedrock",
	"bedrock_converse":       "bedrock",
	"azure-openai":           "azure",
	"azure_openai":           "azure",
	"azure-openai-responses": "azure",
	"github-copilot":         "github_copilot",
	"copilot":                "github_copilot",
	"vercel-ai-gateway":      "vercel_ai_gateway",
	"fireworks":              "fireworks_ai",
	"together":               "together_ai",
	"togetherai":             "together_ai",
	"moonshotai":             "moonshot",
	"mistralai":              "mistral",
	"x-ai":                   "xai",
	"deepseek-official":      "deepseek",
	"opencode-go":            "opencode_go",
	"xiaomi":                 "xiaomi_mimo",
	"cloudflare-workers-ai":  "cloudflare",
	"cohere":                 "cohere_chat",
	"friendli":               "friendliai",
	"lambda":                 "lambda_ai",
}

// UnidentifiedBillingRoute marks a Claude route the hook saw and could not
// name: ANTHROPIC_BASE_URL pointed somewhere, but not at a host AO bills
// against. It is deliberately not a provider — it is the difference between
// "no hook has run yet" and "a hook ran and the answer is not one of ours",
// which an empty hint cannot express and which decides whether the model that
// answered is admissible evidence at all.
const UnidentifiedBillingRoute = "unidentified"

// TrustedClaudeBillingProvider narrows one routing string to a billing identity
// AO is willing to record for a Claude session. Anthropic, z.ai, Bedrock and
// Vertex are the four routes Claude Code can take that AO can name; anything
// else is a string of unknown provenance, and recording it is worse than
// recording nothing, because billing_provider_id is write-once and an
// unrecognised value there is unreachable by every later repair.
//
// Codex is deliberately not narrowed this way. Its rollout reports the provider
// its own config selected, which is a durable fact about who billed the session
// even when no catalog can price it, and blanking it would let the model
// fallback bill an OpenRouter or Azure session at OpenAI list rates.
func TrustedClaudeBillingProvider(raw string) string {
	providerID := CanonicalProviderID(raw)
	switch providerID {
	case "anthropic", "zai", "bedrock", "vertex_ai":
		return providerID
	default:
		return ""
	}
}

// TrustedClaudeRoute narrows one routing string to what may be recorded on a
// binding: a provider AO bills against, or the sentinel saying a route was
// observed and is not one of them.
func TrustedClaudeRoute(raw string) string {
	if provider := TrustedClaudeBillingProvider(raw); provider != "" {
		return provider
	}
	if CanonicalProviderID(raw) == UnidentifiedBillingRoute {
		return UnidentifiedBillingRoute
	}
	return ""
}

// Service tier names preserve the provider-reported speed classification.
const (
	ServiceTierPriority  = "priority"
	ServiceTierFlex      = "flex"
	ServiceTierUltrafast = "ultrafast"
	ServiceTierFast      = "fast"
)
