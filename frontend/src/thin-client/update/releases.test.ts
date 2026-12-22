// @vitest-environment node
import { createHash } from "node:crypto";
import { chmod, link, mkdir, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { installation, parseVersions, stage, workDirectory, type Installation } from "./install";
import { compareStable, GitHubAccessError, parseFeed, publisher, resolveRelease } from "./releases";
import * as native from "./native";

const tag = "v1.10.0";
const target = "client-linux-x64";
const stem = "ao-client-v1.10.0-linux-x64";
const archive = stem + ".tar.gz";
const content = "test archive";
const sha256 = createHash("sha256").update(content).digest("hex");
const entry = { target, archive, size: content.length, sha256 };
const identity = { formatVersion: 1, tag, version: "1.10.0", sourceCommit: "a".repeat(40) };
const feed = { ...identity, publisher, component: "client", channel: "stable", releaseNotes: "Stable",
	apiCompatibility: { min: 1, max: 1 }, targets: [entry] };
const build = { ...identity, target, sourceDate: "2026-01-01T00:00:00Z", schemaCompatibility: "ao-sqlite-" + "b".repeat(40) };
const manifest = { ...build, ...entry };
const assets = new Map(["ao-client.json", stem + ".manifest.json", archive + ".sha256", archive].map((name, i) => [name, i + 1]));
const encoded = (data: unknown) => Buffer.from(JSON.stringify(data));
const release = parseFeed(encoded(feed), tag, target, assets)!;
const api = "https://api.github.com/repos/nathjw/agent-orchestrator/releases";
const row = (id: number, tag_name: string) => ({ id, tag_name, prerelease: false, draft: false, immutable: true });
const feedDigest = (data: unknown) => "sha256:" + createHash("sha256").update(encoded(data)).digest("hex");
const files = [...assets].map(([name, id]) => ({ id, name, state: "uploaded", digest: id === 1 ? feedDigest(feed) : "sha256:" + sha256 }));
let scratch: string;
let install: Installation;
let routes: Record<string, unknown>;
const get = vi.fn(async (url: string | URL, options: RequestInit) => {
	expect(options.credentials).toBe("omit");
	const value = routes[String(url).replace(api, "")];
	if (value instanceof Response) return value;
	if (!value) throw new Error("offline");
	return new Response(typeof value === "string" ? value : JSON.stringify(value));
});

beforeEach(async () => {
	scratch = await mkdtemp(join(tmpdir(), "client-update-"));
	install = { root: scratch, access: "public", current: "v1.9.0", versions: "v1.9.0\n", target };
	routes = {
		"?per_page=100&page=1": [row(2, "v1.9.2"), row(3, tag), row(4, "v2.0.0-rc.1"),
			{ ...row(5, "v2.1.0"), draft: true }, row(6, "v2.0.0")],
		"/6/assets?per_page=100&page=1": files.map(file => ({ ...file, name: file.name.replace(tag, "v2.0.0"), id: file.id + 10 })),
		"/assets/11": { ...feed, tag: "v2.0.0", version: "2.0.0", apiCompatibility: { min: 2, max: 2 },
			targets: [{ ...entry, archive: archive.replace(tag, "v2.0.0") }] },
		"/3/assets?per_page=100&page=1": files,
		"/assets/1": feed, "/assets/2": manifest, "/assets/3": sha256 + "  " + archive + "\n", "/assets/4": content,
	};
	(routes["/6/assets?per_page=100&page=1"] as typeof files)[0].digest = feedDigest(routes["/assets/11"]);
	vi.stubGlobal("fetch", get);
	vi.spyOn(native, "githubToken").mockResolvedValue("synthetic");
});
afterEach(async () => {
	vi.restoreAllMocks();
	vi.unstubAllGlobals();
	vi.unstubAllEnvs();
	get.mockClear();
	await rm(scratch, { recursive: true, force: true });
});

it("chooses the highest compatible stable release anonymously, regardless of order", async () => {
	expect(await resolveRelease("public", target, "v1.9.0")).toEqual(release);
	expect(native.githubToken).not.toHaveBeenCalled();
	for (const [url, options] of get.mock.calls) {
		expect(String(url).startsWith(api)).toBe(true);
		expect(options.headers).not.toHaveProperty("Authorization");
	}
	expect(compareStable(tag, tag + "-rc.2")).toBe(1);
	expect(compareStable(tag, "v2.0.0-rc.2")).toBe(-1);
	expect(await resolveRelease("public", target, "v3.0.0")).toBeUndefined();
	await expect(stage({ ...install, current: tag }, release, scratch, vi.fn())).rejects.toThrow();
});

it("ignores mutable releases and rejects mismatched GitHub feed and archive digests", async () => {
	routes["?per_page=100&page=1"] = [{ ...row(3, tag), immutable: false }];
	expect(await resolveRelease("public", target, "v1.9.0")).toBeUndefined();
	routes["?per_page=100&page=1"] = [row(3, tag)];
	for (const id of [1, 4]) {
		routes["/3/assets?per_page=100&page=1"] = files.map(f => f.id === id ? { ...f, digest: null } : f);
		await expect(resolveRelease("public", target, "v1.9.0")).rejects.toThrow();
	}
});

it.each([401, 403, 404, 429])("classifies public GitHub access failure %i without exposing the response", async status => {
	get.mockResolvedValueOnce(new Response("private diagnostics", { status }));
	await expect(resolveRelease("public", target, "v1.9.0")).rejects.toEqual(new GitHubAccessError());
});

it("uses keyring authentication only at the repository API and never on the asset redirect", async () => {
	const cdn = "https://release-assets.githubusercontent.com/temporary";
	routes["/assets/1"] = Response.redirect(cdn);
	routes[cdn] = feed;
	expect(await resolveRelease("gh", target, "v1.9.0")).toEqual(release);
	expect(native.githubToken).toHaveBeenCalledOnce();
	expect(get.mock.calls[0][1].headers).toHaveProperty("Authorization", "Bearer synthetic");
	expect(get.mock.calls.at(-1)).toEqual([new URL(cdn), expect.not.objectContaining({ headers: expect.anything() })]);
	routes["/assets/1"] = Response.redirect("https://other.invalid/archive");
	await expect(resolveRelease("gh", target, "v1.9.0")).rejects.toThrow();
	expect(get.mock.calls.at(-1)?.[0]).toBe(api + "/assets/1");
});

it.each([{ channel: "preview" }, { publisher: "other" }, { sourceCommit: "bad" }, { component: "daemon" },
	{ version: "1.2.3" }, { apiCompatibility: { min: 0, max: 1 } }, { targets: [entry, entry] },
	{ targets: [{ ...entry, archive: "../other" }] }, { targets: [{ ...entry, target: "client-windows-x64" }] },
])("rejects invalid release metadata %j", change => {
	expect(() => parseFeed(encoded({ ...feed, ...change }), tag, target, assets)).toThrow();
});

it.each([[2, { ...manifest, sourceCommit: "c".repeat(40) }], [3, "wrong checksum"], [4, "truncated"],
	[4, content + "!"], [4, content.toUpperCase()]])("rejects bad sidecar or bytes at asset %s before extraction", async (id, data) => {
	routes["/assets/" + id] = data;
	const extract = vi.spyOn(native, "extract").mockResolvedValue();
	await expect(stage(install, release, scratch, vi.fn())).rejects.toThrow();
	expect(extract).not.toHaveBeenCalled();
});

async function packageFiles(folder: string, info = build) {
	const app = join(folder, "frontend/out/ao-remote-linux-x64");
	await mkdir(join(app, "resources"), { recursive: true });
	await mkdir(join(folder, "scripts"));
	await writeFile(join(folder, "BUILD_INFO.json"), JSON.stringify({ ...info, profile: "remote-only" }));
	for (const file of ["scripts/prepare-thin-sandbox.sh", "run-thin-client.sh", "frontend/out/ao-remote-linux-x64/resources/app.asar",
		"frontend/out/ao-remote-linux-x64/ao-remote"]) {
		await writeFile(join(folder, file), "fixture");
		await chmod(join(folder, file), 0o755);
	}
	return join(app, "ao-remote");
}

it.each([true, false])("checks embedded identity and preserves exact installed feed bytes (valid %s)", async valid => {
	vi.spyOn(native, "extract").mockImplementation(async (_, dir) => {
		await packageFiles(join(dir, stem), valid ? build : { ...build, sourceDate: "different" });
	});
	const result = stage(install, release, scratch, vi.fn());
	if (valid) expect(await readFile(join(await result, "ao-client.json"))).toEqual(encoded(feed));
	else await expect(result).rejects.toThrow();
});

it.skipIf(process.platform !== "linux")("requires the actual active executable under a managed non-source root", async () => {
	const root = join(scratch, ".ao/client");
	const folder = join(root, "releases", tag);
	const exe = await packageFiles(folder);
	await writeFile(join(root, "versions"), tag + "\nv1.9.0\n");
	await writeFile(join(root, "launch"), "launcher");
	await writeFile(join(root, "install.json"), JSON.stringify({ formatVersion: 1, publisher, managedBy: "ao-client", channel: "stable", target, access: "gh" }));
	await writeFile(join(folder, "ao-client.json"), encoded(feed));
	vi.stubEnv("AO_MANAGED_CLIENT_ROOT", root);
	expect(await installation(identity.version, exe, scratch)).toMatchObject({ root, current: tag });
	await expect(installation(identity.version, process.execPath, scratch)).rejects.toThrow();
	await mkdir(join(root, ".git"));
	await expect(installation(identity.version, exe, scratch)).rejects.toThrow();
	expect(() => parseVersions(tag + "\r\n")).toThrow();
	expect(() => parseVersions(tag + "\n../../outside\n")).toThrow();
});

it.skipIf(process.platform !== "linux")("only admits an unconfirmed package for its own activation journal and original pointer", async () => {
	const root = join(scratch, ".ao/client");
	const folder = join(root, "releases", tag);
	const exe = await packageFiles(folder);
	const original = "v1.9.0\nv1.8.0\n";
	const id = "a".repeat(36);
	await writeFile(join(root, "versions"), original);
	await writeFile(join(root, "launch"), "launcher");
	await writeFile(join(root, "install.json"), JSON.stringify({ formatVersion: 1, publisher, managedBy: "ao-client", channel: "stable", target, access: "public" }));
	await writeFile(join(folder, "ao-client.json"), encoded(feed));
	const work = workDirectory(root, id);
	await mkdir(work);
	await writeFile(join(work, "update.json"), JSON.stringify({ id, tag, original, parent: 42 }));
	await link(join(work, "update.json"), join(root, ".activate"));
	vi.stubEnv("AO_MANAGED_CLIENT_ROOT", root);
	vi.stubEnv("AO_CLIENT_ATTEMPT", id);
	await expect(installation(identity.version, exe, scratch)).rejects.toThrow();
	await writeFile(join(folder, ".update-" + id), "");
	expect(await installation(identity.version, exe, scratch)).toMatchObject({ current: tag, versions: tag + "\nv1.9.0\n" });
	expect(await readFile(join(root, "versions"), "utf8")).toBe(original);
	vi.stubEnv("AO_CLIENT_ATTEMPT", "b".repeat(36));
	await expect(installation(identity.version, exe, scratch)).rejects.toThrow();
	vi.stubEnv("AO_CLIENT_ATTEMPT", id);
	await writeFile(join(root, "versions"), "v1.9.1\n");
	await expect(installation(identity.version, exe, scratch)).rejects.toThrow();
});
