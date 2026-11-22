import { afterEach, expect, it, vi } from "vitest";

afterEach(() => {
	vi.unstubAllEnvs();
	vi.resetModules();
});

it("excludes Unreal from every thin harness picker while retaining historical labels", async () => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
	vi.resetModules();
	const { AGENT_OPTIONS, agentLabel } = await import("../../renderer/lib/agent-options");
	expect(AGENT_OPTIONS).not.toContain("unreal-agent");
	expect(AGENT_OPTIONS).toContain("opencode-v2");
	expect(agentLabel("unreal-agent")).toBeTruthy();
});

it("preserves the ordinary upstream catalogue", async () => {
	vi.stubEnv("VITE_AO_THIN_CLIENT", "0");
	vi.resetModules();
	const { AGENT_OPTIONS } = await import("../../renderer/lib/agent-options");
	expect(AGENT_OPTIONS).toContain("unreal-agent");
});
