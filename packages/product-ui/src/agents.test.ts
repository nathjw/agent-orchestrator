import { describe, expect, it } from "vitest";
import { AGENT_OPTIONS, agentLabel, getAgentIdentity } from "./agents";

describe("agent identities", () => {
	it("offers only OpenCode with its durable ID", () => {
		expect(AGENT_OPTIONS).toContain("opencode-v2");
		expect(AGENT_OPTIONS.filter((id) => id.startsWith("opencode"))).toEqual(["opencode-v2"]);
		expect(agentLabel("opencode-v2")).toBe("OpenCode");
		expect(getAgentIdentity("opencode-v2")).toMatchObject({
			id: "opencode-v2",
			label: "OpenCode",
			logoKey: "opencode-v2",
		});
	});
});
