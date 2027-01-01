import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { expect, it } from "vitest";
import { AGENT_OPTIONS } from "../../packages/product-ui/src/agents";

// The native bridge refuses agents it does not list, so it must know every one
// this client can offer.
it("keeps the Android bridge allowlist in step with the shared agents", () => {
	const source = readFileSync(resolve(import.meta.dirname, "../../android/app/src/main/java/io/aoagents/android/Operations.kt"), "utf8");
	const list = /val chatAgents = setOf\(([^)]*)\)/.exec(source)?.[1] ?? "";
	expect([...list.matchAll(/"([^"]+)"/g)].map(match => match[1]).sort()).toEqual([...AGENT_OPTIONS].sort());
});
