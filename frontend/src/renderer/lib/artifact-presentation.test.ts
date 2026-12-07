import { describe, expect, it } from "vitest";
import { authoredArtifacts, presentationIdentity } from "./artifact-presentation";
import { resolveResourceReference } from "./artifact-reference";
import type { SessionArtifact } from "../types/workspace";
const href = (path = "one.png") => `ao://sessions/project/owner/artifacts/${path}`;
const link = (label = "Before", path?: string) => `[${label}](${href(path)})`;
it("preserves labels' source order and offsets in a standalone comparison", () => {
	const text = `${link()} · ${link("After", "two.png")}`;
	expect(authoredArtifacts(text)).toEqual([
		{ href: href(), offset: 0, layout: "standalone" },
		{ href: href("two.png"), offset: text.indexOf("[After]"), layout: "standalone" },
	]);
});
it.each([
	`See ${link()} for detail.`, `- ${link()}`, `| Evidence |\n| --- |\n| ${link()} |`, `Citation[^1]\n\n[^1]: ${link()}`,
])("keeps prose, lists, tables and citations compact: %s", text => {
	expect(authoredArtifacts(text)).toHaveLength(1);
	expect(authoredArtifacts(text)[0].layout).toBe("compact");
});
it.each([`\`${link()}\``, `\`\`\`log\n${link()}\n\`\`\``, `> ${link()}`, href(), `\\[Before](${href()})`, `[![thumbnail](${href()})](${href("page.html")})`])("never embeds inert or document-linked material: %s", text => {
	expect(authoredArtifacts(text)).toEqual([]);
});
it("collects image syntax without treating a document thumbnail as a gallery action", () => {
	expect(authoredArtifacts(`![image](${href()})`)).toHaveLength(1);
});
describe("presentation identity", () => {
	const file = { id: "id", path: "one.png", name: "one", kind: "file", sha256: "version-a" } as SessionArtifact;
	function identity(hostId = "host", sessionId = "owner", savedVersion?: number, sha256 = "version-a") {
		const result = resolveResourceReference({ kind: "artifact", hostId, sessionId, projectId: "project", path: file.path, savedVersion }, [{ ...file, sha256 }]);
		if (result.status !== "resolved") throw Error("fixture");
		return presentationIdentity(result.resource);
	}
	it("never merges hosts, owners, saved versions or replacements", () => {
		expect(new Set([identity(), identity("other"), identity("host", "child"), identity("host", "owner", 1), identity("host", "owner", 2), identity("host", "owner", undefined, "version-b")]).size).toBe(6);
	});
});
it("resolves reference-style links without turning the definitions into presentations", () => {
	expect(authoredArtifacts(`[Before][a] · [After][b]\n\n[a]: ${href()}\n[b]: ${href("two.png")}`)).toEqual([
		{ href: href(), offset: 0, layout: "standalone" },
		{ href: href("two.png"), offset: 14, layout: "standalone" },
	]);
});
it("uses the rendered math dialect when collecting candidates", () => {
	expect(authoredArtifacts(`$$\n${link()}\n$$`, true)).toEqual([]);
});
