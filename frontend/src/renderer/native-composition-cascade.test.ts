import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
const css = readFileSync(resolve(process.cwd(), "src/renderer/styles.css"), "utf8");
type Rule = { selector: string; body: string };

function rules(): Rule[] {
	// Flat top-level parse is enough: the native-composition cascade is written
	// as plain top-level rules, not nested inside media/layer blocks.
	return css
		.split("}")
		.map((chunk) => {
			const open = chunk.indexOf("{");
			if (open === -1) return null;
			return { selector: chunk.slice(0, open).trim(), body: chunk.slice(open + 1).trim() };
		})
		.filter((rule): rule is Rule => rule !== null);
}

describe("Files popout geometry", () => {
	it.each([".files-popout-frame"])("spans the expanded %s to both window edges", (selector) => {
		const frameRules = rules().filter((rule) => rule.selector.split(",").some((part) => part.trim().endsWith(selector)));
		const insets = frameRules.flatMap((rule) => [...rule.body.matchAll(/(?:^|[;\s])(left|right|inset-inline):\s*([^;]+);/g)]);
		expect(insets.map((match) => match[1])).toEqual(expect.arrayContaining(["left", "right"]));
		for (const [, property, value] of insets) expect(`${property}: ${value.trim()}`).toBe(`${property}: 0`);
	});

	it("masks the reserved macOS titlebar band for the files popout", () => {
		const maskRule = rules().find((rule) => rule.selector.endsWith(".files-popout-overlay--mac-windowed::before"));
		expect(maskRule?.body).toMatch(/top:\s*calc\(-1 \* var\(--size-traffic-light-clearance\)\)/);
		expect(maskRule?.body).toMatch(/height:\s*var\(--size-traffic-light-clearance\)/);
		expect(maskRule?.body).toMatch(/background:\s*var\(--bg\)/);
	});

});
