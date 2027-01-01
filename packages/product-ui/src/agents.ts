/** Every supported agent, in display order. The ids and options derive from this. */
export const AGENT_LABELS = {
	"claude-code": "Claude Code",
	codex: "Codex",
	"opencode-v2": "OpenCode",
	"deepseek-harness": "DeepSeek",
	grok: "Grok",
} as const;

export type AgentId = keyof typeof AGENT_LABELS;
export const AGENT_OPTIONS = Object.keys(AGENT_LABELS) as AgentId[];
export type AgentOption = AgentId;

export type AgentIdentity = {
	id: string;
	label: string;
	logoKey?: string;
	initial: string;
};

export const AGENT_IDENTITIES: ReadonlyMap<AgentId, AgentIdentity> = new Map(
	AGENT_OPTIONS.map((id) => [
		id,
		{
			id,
			label: AGENT_LABELS[id],
			logoKey: id,
			initial: AGENT_LABELS[id].charAt(0).toUpperCase(),
		},
	]),
);

const identityAliases: Readonly<Record<string, AgentIdentity>> = {
	claude: {
		id: "claude",
		label: "Claude",
		logoKey: "claude",
		initial: "C",
	},
};

export function getAgentIdentity(provider: string): AgentIdentity {
	const identity = identityAliases[provider] ?? findAgentIdentity(provider);
	if (identity) {
		return identity;
	}
	return {
		id: provider,
		label: provider || "Unknown agent",
		initial: provider.charAt(0).toUpperCase() || "?",
	};
}

export function agentLabel(provider: string): string {
	return provider in AGENT_LABELS ? AGENT_LABELS[provider as AgentId] : provider;
}

function findAgentIdentity(provider: string): AgentIdentity | undefined {
	for (const id of AGENT_OPTIONS) {
		if (id === provider) return AGENT_IDENTITIES.get(id);
	}
	return undefined;
}

/** For surfaces that otherwise display the harness ID verbatim. */
export function harnessDisplayName(id: string): string {
	return id === "opencode-v2" ? AGENT_LABELS[id] : id;
}
