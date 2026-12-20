import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { downloadArchive } from "./download-archive.mjs";

const source = {
	url: "https://primary.example/archive",
	mirrors: ["https://first.example/archive", "https://second.example/archive"],
	sha256: createHash("sha256").update("good").digest("hex"),
};

function scratch(t) {
	const dir = mkdtempSync(join(tmpdir(), "ao-archive-"));
	t.after(() => rmSync(dir, { recursive: true, force: true }));
	return dir;
}

test("a bad digest and an unavailable mirror fall through to a verified archive", async (t) => {
	const dir = scratch(t);
	const archive = join(dir, "archive");
	writeFileSync(archive, "bad cache");
	const requests = [];
	await downloadArchive(source, archive, async (url) => {
		assert.deepEqual(readdirSync(dir), []);
		requests.push(url);
		if (url === source.url) return new Response("bad download");
		if (url === source.mirrors[0]) return new Response(null, { status: 503 });
		return new Response("good");
	});
	assert.deepEqual(requests, [source.url, ...source.mirrors]);
	assert.equal(readFileSync(archive, "utf8"), "good");
	await downloadArchive(source, archive, () => assert.fail("verified cache should avoid all requests"));
});

test("rejects mismatches from every source without leaving an archive or partial file", async (t) => {
	const dir = scratch(t);
	await assert.rejects(downloadArchive(source, join(dir, "archive"), async () => new Response("bad")), /sha256 mismatch/);
	assert.deepEqual(readdirSync(dir), []);
});
