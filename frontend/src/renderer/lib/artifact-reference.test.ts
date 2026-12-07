import { describe, expect, it } from "vitest";
import { artifactReference, attachmentReference, resolveResourceReference, type ResourceReference } from "./artifact-reference";
import type { SessionArtifact } from "../types/workspace";

const owner = { hostId: "host-a", projectId: "project", sessionId: "child" };
const file: SessionArtifact = { id: "stable", path: "new image #?.svg", previousPaths: ["old.png"], name: "New diagram", kind: "file", size: 12, updatedAt: "now", sha256: "hash" };
const reference: ResourceReference = { ...owner, kind: "artifact", path: "old.png" };
const resolve = (ref = reference, files = [file]) => {
	const result = resolveResourceReference(ref, files);
	if (result.status !== "resolved") throw new Error(result.status);
	return result.resource;
};

describe("resource identity", () => {
	it("follows renames but gives a reused path to its current occupant", () => {
		expect(resolve()).toMatchObject({ artifactId: "stable", path: file.path, mediaType: "image", displayName: "New diagram" });
		const replacement = { ...file, id: "replacement", path: "old.png", previousPaths: [] };
		expect(resolve(reference, [file, replacement]).artifactId).toBe("replacement");
		expect(resolve({ ...reference, artifactId: "stable" }, [file, replacement]).path).toBe(file.path);
	});
	it("qualifies deduplication by host, owner and live versus saved version", () => {
		const live = resolve();
		expect(live.version).toEqual({ kind: "live", currentFingerprint: "hash" });
		expect(resolve({ ...reference, savedVersion: 2 }).version).toEqual({ kind: "saved", number: 2, currentFingerprint: "hash" });
		const identities = [live, resolve({ ...reference, savedVersion: 2 }), resolve({ ...reference, hostId: "host-b" }), resolve({ ...reference, sessionId: "other" })].map(resource => resource.identity);
		expect(new Set(identities).size).toBe(4);
		expect(resolve(reference, [{ ...file, path: "renamed.svg", sha256: "changed" }]).identity).toBe(live.identity);
	});
	it("preserves spaces and encoded punctuation without decoding twice", () => {
		const parsed = artifactReference("ao://sessions/project/child/artifacts/a%20b%23%3F%2523.png", "host-a");
		expect(parsed?.path).toBe("a b#?%23.png");
	});
	it.each(["../x.png", "x/../a.png", "a//b.png", "/a.png", "a\\b.png", "a\u0000.png"])("rejects invalid path %j", path => {
		expect(resolveResourceReference({ ...reference, path }, [{ ...file, path }]).status).toBe("unavailable");
	});
	it.each(["%2e%2e/x.png", "%2Fetc.png", "bad%ZZ.png", "x%00.png", "a//b.png"])("rejects invalid canonical segments %s", path => {
		expect(artifactReference(`ao://sessions/project/child/artifacts/${path}`, "host-a")).toBeUndefined();
	});
	it("reports missing files and stable IDs without falling through to a reused path", () => {
		expect(resolveResourceReference(reference, []).status).toBe("unavailable");
		expect(resolveResourceReference({ ...reference, artifactId: "deleted" }, [file]).status).toBe("unavailable");
	});
	it("resolves only valid staged references through an explicit owner", () => {
		const ref = attachmentReference(".ao/attachments/attachment-abc.png", owner)!;
		expect(resolveResourceReference(ref)).toMatchObject({ status: "resolved", resource: { ...owner, kind: "attachment", mediaType: "image" } });
		for (const path of ["/tmp/a.png", "file:///tmp/a.png", ".ao/attachments/../../secret", ".ao/attachments/arbitrary.png"])
			expect(attachmentReference(path, owner)).toBeUndefined();
	});
});
