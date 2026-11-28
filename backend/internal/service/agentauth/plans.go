package agentauth

import (
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/copilot"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/kimi"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/shellterm"
)

// plans is the code-reviewed authentication allowlist in stable Harness
// settings order. Commands must be added here, never supplied by clients.
// qwenAuthInput works with Qwen's default editor and its optional Vim mode.
// In NORMAL, i enters INSERT and Backspace is harmless on the empty prompt; in
// INSERT/default mode, Backspace removes the literal i before /auth is entered.
const qwenAuthInput = "i\x7f/auth\r"

var plans = []Plan{
	plan("docker-agent", ActionSetup, "Set up Docker Agent", []string{"docker-agent", "setup"}, "Native model setup: connect Anthropic, OpenAI or Google and Docker Agent saves the key in its own env file, which Orchestrator's default configuration uses. To use your own YAML, set AO_DOCKER_AGENT_CONFIG to its absolute path. Authorization is checked by the provider on a live turn.", "https://docs.docker.com/ai/docker-agent/getting-started/quickstart/"),
	loginMenuPlan("claude-code", "claude-login", nil, "Log in to Claude Code", []string{"claude", "auth", "login"}, "Choose Claude subscription, Anthropic Console, SSO, or setup token", "https://code.claude.com/docs/en/installation"),
	loginMenuPlan("codex", "codex-login", []string{"--use-default-credential-store"}, "Log in to Codex", []string{"codex", "login"}, "Choose ChatGPT, device code, API key, or access token", "https://github.com/openai/codex"),
	plan("opencode", ActionLogin, "Log in to OpenCode", []string{"opencode", "auth", "login"}, "Native provider chooser", "https://github.com/anomalyco/opencode"),
	plan("opencode-v2", ActionLogin, "Log in to OpenCode 2", []string{"opencode", "auth", "login"}, "Native provider chooser", "https://opencode.ai/v2/docs"),
	copilotLoginPlan(),
	plan("grok", ActionLogin, "Log in to Grok", []string{"grok", "login"}, "Native login; device-auth remains available inside the CLI", "https://docs.x.ai/build/overview"),
	kimiLoginPlan(),
	geminiSetupPlan(),
	terminalInputPlan("qwen", ActionSetup, "Set up Qwen", []string{"qwen"}, qwenAuthInput, "Select Open setup after Qwen finishes starting to configure a model provider", "https://qwenlm.github.io/qwen-code-docs/en/users/configuration/auth/"),
	// DeepSeek Harness has no login subcommand — credentials are records in its
	// own store (~/.dsh/.credentials.yaml) — but the web profile serves the
	// Models page that writes them, which is the route a failed run names
	// ("store DEEPSEEK_API_KEY through the credentials service (the web Models
	// page writes it)"). The profile prints a tokenised URL and opens it, so
	// setup lands on the page that does the work rather than on a docs link.
	plan("deepseek-harness", ActionSetup, "Set up DeepSeek", []string{"dsh", "--profile", "web"}, "Opens DeepSeek's Models page to store an API key and pick a model route; leave it running until the key is saved", "https://github.com/deepseek-ai/deepseek-harness"),
}

func terminalInputPlan(agentID string, action Action, title string, command []string, terminalInput, guidance, docs string) Plan {
	p := plan(agentID, action, title, command, guidance, docs)
	p.terminalInput = terminalInput
	return p
}

// kimiLoginPlan opens Kimi's TUI and injects /login so the native platform
// picker (Kimi Code browser login and Kimi Platform API keys) is offered;
// the bare `kimi login` subcommand only runs the device-code flow. The input
// is sent automatically once Kimi renders its unauthenticated ready message,
// without relying on a fixed startup delay. initialInput carries no trailing
// Enter because terminal delivery
// (SendMessage) presses it. Kimi's first-run "Trust this folder?" dialog would
// swallow that input in AO's private auth workspace, so the workspace trust
// record is seeded first.
func kimiLoginPlan() Plan {
	p := plan("kimi", ActionLogin, "Log in to Kimi", []string{"kimi"}, "Kimi opens its login picker automatically", "https://moonshotai.github.io/kimi-code/en/")
	p.initialInput = "/login"
	p.initialInputReadyStates = []shellterm.InitialInputReadyState{{Text: "Run /login or /provider to get started."}}
	p.prepareWorkspace = kimi.EnsureWorkspaceTrusted
	return p
}

// copilotLoginPlan opens Copilot's TUI and injects /login so its native
// account picker (GitHub.com, GitHub Enterprise Cloud, or Microsoft Entra) is
// offered; the bare `copilot login` subcommand jumps straight into the
// GitHub.com browser flow. The input is sent once the composer footer renders,
// or after the bounded ready wait when slow hooks delay that footer.
// Copilot's "Confirm folder trust" dialog would swallow that input in AO's
// private auth workspace, so the folder is recorded as trusted first.
func copilotLoginPlan() Plan {
	p := plan("copilot", ActionLogin, "Log in to GitHub Copilot", []string{"copilot"}, "Copilot opens its account picker automatically", "https://docs.github.com/en/copilot/how-tos/copilot-cli/set-up-copilot-cli/install-copilot-cli")
	p.initialInput = "/login"
	p.initialInputReadyStates = []shellterm.InitialInputReadyState{{Text: "/ commands"}}
	p.sendInitialInputOnReadyTimeout = true
	p.prepareWorkspace = copilot.EnsureWorkspaceTrusted
	return p
}

// geminiSetupPlan waits for Gemini's editor to render, types /auth, then waits
// for the command completion to prove the slash-command registry is loaded
// before pressing Enter. Gemini's --prompt-interactive flag (and submitting
// too early during startup) treats /auth as a model prompt instead.
func geminiSetupPlan() Plan {
	p := plan("gemini", ActionSetup, "Set up Gemini CLI", []string{"gemini"}, "Gemini opens its authentication picker automatically; if /auth remains in the editor, press Enter once command completion appears", "https://geminicli.com/docs/get-started/authentication/")
	p.initialInputReadyStates = []shellterm.InitialInputReadyState{
		{Text: "How would you like to authenticate for this project?", SkipInput: true},
		{
			Text:            "Type your message or @path/to/file",
			RawPrefix:       "/auth",
			SubmitReadyText: "Manage authentication",
		},
	}
	return p
}

func loginMenuPlan(agentID, launcher string, launcherArgs []string, title string, command []string, guidance, docs string) Plan {
	p := plan(agentID, ActionLogin, title, command, guidance, docs)
	p.launcher = launcher
	p.launcherArgs = launcherArgs
	return p
}

var planByAgentID = func() map[string]Plan {
	out := make(map[string]Plan, len(plans))
	for _, plan := range plans {
		out[plan.AgentID] = plan
	}
	return out
}()

func plan(agentID string, action Action, title string, command []string, guidance, docs string) Plan {
	logout := logoutCommand(agentID)
	return Plan{
		LogoutCommand:    strings.Join(logout, " "),
		logoutCommand:    logout,
		AgentID:          agentID,
		Action:           action,
		LaunchMode:       LaunchTerminal,
		DisplayCommand:   strings.Join(command, " "),
		Guidance:         guidance,
		DocumentationURL: docs,
		command:          command,
		title:            title,
	}
}

// Only documented CLI subcommands belong here. An absent entry explicitly
// means unsupported; do not infer logout from login or delete credential files.
func logoutCommand(agentID string) []string {
	switch agentID {
	case "claude-code":
		return []string{"claude", "auth", "logout"}
	case "codex":
		return []string{"codex", "logout"}
	case "opencode", "opencode-v2":
		return []string{"opencode", "auth", "logout"}
	default:
		return nil
	}
}
