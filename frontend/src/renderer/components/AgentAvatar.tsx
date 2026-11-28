import {
	AgentAvatar as ProductAgentAvatar,
	getAgentIdentity,
	type AgentAvatarProps,
	type AgentLogoSources,
} from "@aoagents/product-ui";
import claudeLogo from "../assets/agents/claude.svg";
import claudeCodeLogo from "../assets/agents/claude-code.svg";
import codexLogo from "../assets/agents/codex.svg";
import copilotDarkLogo from "../assets/agents/copilot-dark.svg";
import copilotLightLogo from "../assets/agents/copilot-light.svg";
// docker/docker-agent (Apache-2.0): docs/assets/docker-mark.svg and docker-mark-white.svg.
import dockerAgentDarkLogo from "../assets/agents/docker-agent-dark.svg";
import dockerAgentLightLogo from "../assets/agents/docker-agent-light.svg";
import deepseekHarnessDarkLogo from "../assets/agents/deepseek-harness-dark.svg";
import deepseekHarnessLightLogo from "../assets/agents/deepseek-harness-light.svg";
import geminiLogo from "../assets/agents/gemini.svg";
import grokDarkLogo from "../assets/agents/grok-dark.svg";
import grokLightLogo from "../assets/agents/grok-light.svg";
import kimiDarkLogo from "../assets/agents/kimi-dark.svg";
import kimiLightLogo from "../assets/agents/kimi-light.svg";
import opencodeDarkLogo from "../assets/agents/opencode-dark.svg";
import opencodeLightLogo from "../assets/agents/opencode-light.svg";
import qwenDarkLogo from "../assets/agents/qwen-dark.svg";
import qwenLightLogo from "../assets/agents/qwen-light.svg";

// Official brand marks keyed by the harness name AO stores on session.provider.
// A { light, dark } pair is used where the brand ships separate marks for each
// background; a single mark reads on both. Agents without an asset fall back to
// a lettered tile.
const LOGOS: AgentLogoSources = {
	codex: codexLogo,
	"claude-code": claudeCodeLogo,
	claude: claudeLogo,
	opencode: { light: opencodeLightLogo, dark: opencodeDarkLogo },
	"opencode-v2": { light: opencodeLightLogo, dark: opencodeDarkLogo },
	copilot: { light: copilotLightLogo, dark: copilotDarkLogo },
	grok: { light: grokLightLogo, dark: grokDarkLogo },
	gemini: geminiLogo,
	qwen: { light: qwenLightLogo, dark: qwenDarkLogo },
	"docker-agent": { light: dockerAgentLightLogo, dark: dockerAgentDarkLogo },
	kimi: { light: kimiLightLogo, dark: kimiDarkLogo },
	"deepseek-harness": { light: deepseekHarnessLightLogo, dark: deepseekHarnessDarkLogo },
};

/**
 * Agent mark for board/task cards: the harness's real brand logo rendered bare —
 * no tile, border, or background — so each brand's own shape shows (codex,
 * claude, … carry their own rounded backgrounds). Agents without an
 * asset fall back to a bare initial. Kept small so the title stays the hero.
 *
 * The provider is exposed as the accessible name (alt / aria-label), not just a
 * hover title, so surfaces that show the logo in place of visible agent text —
 * e.g. the archive cards — still name the agent for screen readers.
 */
export function AgentAvatar({ provider, className, decorative = false }: AgentAvatarProps) {
	return <ProductAgentAvatar className={className} decorative={decorative} logoSources={LOGOS} provider={provider} />;
}

/** The logo an agent draws, or none. */
function logoFor(provider: string): AgentLogoSources[string] {
	const key = getAgentIdentity(provider).logoKey;
	return key ? LOGOS[key] : undefined;
}

function sameLogo(a: AgentLogoSources[string], b: AgentLogoSources[string]): boolean {
	if (!a || !b) return false;
	if (typeof a === "string" || typeof b === "string") return a === b;
	return a.light === b.light && a.dark === b.dark;
}

/** Whether another agent draws the same logo (OpenCode and OpenCode 2), so the mark alone does not name the agent. */
export function sharesAgentMark(provider: string): boolean {
	const logo = logoFor(provider);
	const own = getAgentIdentity(provider).logoKey;
	return Object.entries(LOGOS).some(([key, other]) => key !== own && sameLogo(logo, other));
}

export type { AgentAvatarProps };
