import { AGENT_OPTIONS as upstreamAgentOptions } from "@aoagents/product-ui";

export const AGENT_OPTIONS = import.meta.env.VITE_AO_THIN_CLIENT === "1"
	? upstreamAgentOptions.filter((agent) => agent !== "unreal-agent")
	: upstreamAgentOptions;

export {
	AGENT_LABELS,
	agentLabel,
	hasAgentCapability,
} from "@aoagents/product-ui";
export type {
	AgentAvailability,
	AgentCapability,
	AgentId,
	AgentIdentity,
	AgentOption,
	AgentProfile,
} from "@aoagents/product-ui";
