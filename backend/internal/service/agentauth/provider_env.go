package agentauth

import (
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/providerkeys"
)

var publishProviderKey = providerkeys.Publish

// deviceSupported reports that publishProviderKey can reach programs started
// outside AO on this platform.
var deviceSupported = providerkeys.DeviceSupported

// Environment methods are deliberately per harness. A key is offered only
// where that CLI has a documented environment credential source. The same
// provider key is device-wide for AO-launched sessions, regardless of project.
var providerEnvironment = map[string][]LoginMethod{
	"claude-code": {{"env_ANTHROPIC_API_KEY", "Anthropic API key", true}},
	"opencode":    {{"env_GEMINI_API_KEY", "Gemini API key", true}, {"env_DEEPSEEK_API_KEY", "DeepSeek API key", true}, {"env_GROQ_API_KEY", "Groq API key", true}, {"env_XAI_API_KEY", "xAI API key", true}, {"env_MISTRAL_API_KEY", "Mistral API key", true}},
	"opencode-v2": {{"env_GEMINI_API_KEY", "Gemini API key", true}, {"env_DEEPSEEK_API_KEY", "DeepSeek API key", true}, {"env_GROQ_API_KEY", "Groq API key", true}, {"env_XAI_API_KEY", "xAI API key", true}, {"env_MISTRAL_API_KEY", "Mistral API key", true}},
	"grok":        {{"env_XAI_API_KEY", "xAI API key", true}},
	"qwen":        {{"env_DASHSCOPE_API_KEY", "DashScope API key (China endpoint)", true}, {"env_OPENAI_API_KEY", "OpenAI API key", true}, {"env_ANTHROPIC_API_KEY", "Anthropic API key", true}, {"env_GEMINI_API_KEY", "Gemini API key", true}, {"env_OPENROUTER_API_KEY", "OpenRouter API key", true}},
	"kimi":        {{"env_KIMI_API_KEY", "Kimi API key", true}, {"env_MOONSHOT_API_KEY", "Moonshot API key", true}},
	// Docker Agent's generated default config reads these; GEMINI_API_KEY is
	// passed on as GOOGLE_API_KEY for its google provider.
	"docker-agent": {{"env_ANTHROPIC_API_KEY", "Anthropic API key", true}, {"env_OPENAI_API_KEY", "OpenAI API key", true}, {"env_GEMINI_API_KEY", "Gemini API key", true}},
}

func environmentMethod(agentID, method string) (string, bool) {
	for _, candidate := range providerEnvironment[agentID] {
		if candidate.ID == method {
			return strings.TrimPrefix(method, "env_"), true
		}
	}
	return "", false
}
