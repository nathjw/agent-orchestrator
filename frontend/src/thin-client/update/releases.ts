import { createHash } from "node:crypto";
import { open } from "node:fs/promises";
import { join } from "node:path";
import { githubToken, LoginRequired } from "./native";

export const publisher = "nathjw/agent-orchestrator";
const api = `https://api.github.com/repos/${publisher}/releases`;
const targets = ["client-linux-x64", "client-windows-x64", "client-macos-arm64", "client-macos-x64"];
export class GitHubAccessError extends Error {}
export type Access = "public" | "gh";

export function check(ok: unknown): asserts ok {
	if (!ok) throw new Error("Invalid client release or installation.");
}

export function validTag(tag: unknown): tag is string {
	return typeof tag === "string" && /^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-[\w.-]+)?$/.test(tag)
		&& (!tag.includes("-") || tag.slice(tag.indexOf("-") + 1).split(".").every(id =>
			/^[A-Za-z0-9-]+$/.test(id) && !/^0\d+$/.test(id)));
}

// Candidates are stable. A preview with the same core sorts below its final release.
export function compareStable(candidate: string, installed: string) {
	check(validTag(candidate) && !candidate.includes("-") && validTag(installed));
	const left = candidate.slice(1).split(".");
	const right = installed.slice(1).split("-")[0].split(".");
	for (let i = 0; i < 3; i++) {
		const difference = BigInt(left[i]) - BigInt(right[i]);
		if (difference) return difference > 0n ? 1 : -1;
	}
	return installed.includes("-") ? 1 : 0;
}

type Entry = { target: string; archive: string; sha256: string; size: number };
export type Identity = { formatVersion: 1; version: string; tag: string; sourceCommit: string };
export type Build = Identity & { target: string; schemaCompatibility: string; sourceDate: string };
export type Release = {
	identity: Identity;
	entry: Entry;
	feed: Buffer;
	assets: Map<string, number>;
};

function positive(n: unknown): n is number {
	return typeof n === "number" && Number.isSafeInteger(n) && n > 0;
}

export function parseFeed(feed: Buffer, tag: string, target: string, assets: Map<string, number>): Release | undefined {
	const data = JSON.parse(feed.toString());
	const { formatVersion, version, sourceCommit, apiCompatibility: range } = data;
	check(formatVersion === 1 && data.publisher === publisher && data.component === "client"
		&& data.channel === "stable" && validTag(tag) && !tag.includes("-") && data.tag === tag && version === tag.slice(1)
		&& typeof sourceCommit === "string" && /^[0-9a-f]{40}$/.test(sourceCommit)
		&& typeof data.releaseNotes === "string" && data.releaseNotes.trim()
		&& positive(range.min) && positive(range.max) && range.min <= range.max
		&& Array.isArray(data.targets) && data.targets.length);
	const seen = new Set<string>();
	let selected: Entry | undefined;
	for (const { target: name, archive, sha256, size } of data.targets) {
		check(targets.includes(name) && !seen.has(name));
		seen.add(name);
		const stem = `ao-client-${tag}-${name.slice(7)}`;
		check(archive === stem + (name === "client-linux-x64" ? ".tar.gz" : ".zip")
			&& positive(size) && typeof sha256 === "string" && /^[0-9a-f]{64}$/.test(sha256)
			&& assets.has(archive) && assets.has(archive + ".sha256") && assets.has(stem + ".manifest.json"));
		if (name === target) selected = { target, archive, sha256, size };
	}
	if (range.min > 1 || !selected) return;
	return { identity: { formatVersion, version, tag, sourceCommit }, entry: selected, assets, feed };
}

// The inventory supplies numeric IDs only. Never follow feed URLs or forward
// GitHub credentials to the temporary asset storage origin.
async function github(access: Access) {
	const token = access === "gh" ? await githubToken() : undefined;
	async function request(endpoint: string, asset: boolean, large = false) {
		const signal = AbortSignal.timeout(large ? 15 * 60_000 : 30_000);
		const headers: Record<string, string> = { Accept: asset ? "application/octet-stream" : "application/vnd.github+json" };
		if (token) headers.Authorization = "Bearer " + token;
		let response = await fetch(api + endpoint, { signal, headers, redirect: "manual", credentials: "omit" });
		if (asset && response.status === 302) {
			await response.body?.cancel();
			const url = new URL(response.headers.get("location") ?? "");
			check(url.origin === "https://release-assets.githubusercontent.com" && !url.username && !url.password);
			response = await fetch(url, { signal, redirect: "error", credentials: "omit" });
		}
		if (response.status !== 200 || !response.body) {
			await response.body?.cancel();
			if (token && [401, 403, 404].includes(response.status)) throw new LoginRequired();
			if ([401, 403, 404, 429].includes(response.status)) throw new GitHubAccessError();
			throw new Error("GitHub download failed.");
		}
		return response.body;
	}
	async function bytes(endpoint: string, asset: boolean) {
		const body = await request(endpoint, asset);
		const chunks = [];
		let size = 0;
		for await (const chunk of body) {
			size += chunk.length;
			check(size <= (asset ? 1024 * 1024 : 16 * 1024 * 1024));
			chunks.push(chunk);
		}
		return Buffer.concat(chunks);
	}
	async function* pages(endpoint: string) {
		for (let page = 1; ; ++page) {
			const rows = JSON.parse((await bytes(`${endpoint}?per_page=100&page=${page}`, false)).toString());
			check(Array.isArray(rows) && rows.length <= 100);
			for (const row of rows) {
				check(positive(row.id));
				yield row;
			}
			if (rows.length < 100) return;
		}
	}
	return { pages, asset: (id: number) => bytes("/assets/" + id, true),
		archive: (id: number) => request("/assets/" + id, true, true) };
}

export async function resolveRelease(access: Access, target: string, current: string) {
	const source = await github(access);
	const releases = new Map<string, number>();
	for await (const row of source.pages("")) {
		const tag = row.tag_name;
		if (row.immutable !== true || row.draft !== false || !validTag(tag) || tag.includes("-") || compareStable(tag, current) <= 0) continue;
		check(row.prerelease === false && !releases.has(tag));
		releases.set(tag, row.id);
	}
	for (const [tag, id] of [...releases].sort(([a], [b]) => compareStable(b, a))) {
		const assets = new Map<string, number>();
		const digests = new Map<string, string>();
		for await (const row of source.pages(`/${id}/assets`)) {
			if (!/^ao-client(-|\.json)/.test(row.name)) continue;
			check(row.state === "uploaded" && !assets.has(row.name));
			assets.set(row.name, row.id);
			digests.set(row.name, row.digest);
		}
		if (!assets.size) continue;
		const feed = assets.get("ao-client.json");
		check(feed);
		const bytes = await source.asset(feed);
		check(digests.get("ao-client.json") === "sha256:" + createHash("sha256").update(bytes).digest("hex"));
		const release = parseFeed(bytes, tag, target, assets);
		if (release) {
			check(digests.get(release.entry.archive) === "sha256:" + release.entry.sha256);
			return release;
		}
	}
	return undefined;
}

export async function download(access: Access, release: Release, scratch: string, progress: (percent: number) => void) {
	const { identity, entry, assets } = release;
	const source = await github(access);
	const stem = entry.archive.replace(/\.(tar\.gz|zip)$/, "");
	const manifest = JSON.parse((await source.asset(assets.get(stem + ".manifest.json")!)).toString());
	for (const [key, value] of Object.entries({ ...identity, ...entry })) check(manifest[key] === value);
	const { sourceDate, schemaCompatibility } = manifest;
	check(typeof sourceDate === "string" && sourceDate.trim() && typeof schemaCompatibility === "string"
		&& /^ao-sqlite-[0-9a-f]{40}$/.test(schemaCompatibility));
	const checksum = await source.asset(assets.get(entry.archive + ".sha256")!);
	check(checksum.toString().trim() === entry.sha256 + "  " + entry.archive);

	const archive = join(scratch, entry.archive);
	const file = await open(archive, "wx", 0o600);
	const hash = createHash("sha256");
	let received = 0;
	let last = -1;
	try {
		for await (const chunk of await source.archive(assets.get(entry.archive)!)) {
			received += chunk.length;
			check(received <= entry.size);
			hash.update(chunk);
			await file.writeFile(chunk);
			const percent = Math.floor(100 * received / entry.size);
			if (percent !== last) {
				last = percent;
				progress(percent);
			}
		}
		check(received === entry.size && hash.digest("hex") === entry.sha256);
	} finally {
		await file.close();
	}
	return { archive, stem, build: { ...identity, target: entry.target, sourceDate, schemaCompatibility } };
}
