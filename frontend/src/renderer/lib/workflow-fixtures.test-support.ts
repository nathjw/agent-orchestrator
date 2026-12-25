import { readFileSync, readdirSync } from "node:fs";
import { resolve } from "node:path";
import { load } from "js-yaml";
import type { Definition } from "./workflow-definitions";
import type { Fields } from "./workflow-session";

// Shared editor fixtures use the engine's actual source. Only the test
// host emulates its JSON projection; daemon tests cover Import and storage.
export const workflowFixtures = [
	"implementation", "planning", "testdata/panel", "testdata/specification",
	"testdata/design", "testdata/research", "testdata/open-research", "testdata/architecture",
];

export function fixtureDefinition(name: string): Definition {
	const source = readFileSync(resolve("../backend/internal/workflow", name + ".yaml"), "utf8");
	const doc = load(source) as Fields;
	return { ref: String(doc.id), source, document: JSON.stringify(doc), revision: 1, published: false };
}

export const fixtureTemplates = readdirSync(resolve("../backend/internal/workflow/templates"))
	.filter(file => file.endsWith(".yaml"))
	.map(file => {
		const source = readFileSync(resolve("../backend/internal/workflow/templates", file), "utf8");
		const doc = load(source) as Fields;
		return {
			ref: String(doc.id),
			source: JSON.stringify(doc),
			name: String(doc.name),
			description: String(doc.description),
			revision: 0,
			generation: 0,
			archived: false,
			published: true,
			included: true,
		};
	});
