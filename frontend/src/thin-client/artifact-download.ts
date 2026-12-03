import { createWriteStream } from "node:fs";
import { rename, rm } from "node:fs/promises";
import { randomUUID } from "node:crypto";
import path from "node:path";
import { Readable, Transform } from "node:stream";
import { pipeline } from "node:stream/promises";

export type ArtifactDownloadRequest = { sessionId: string; path: string; version?: number };
export const MAX_ARTIFACT_DOWNLOAD_BYTES = 1024 * 1024 * 1024;

/** Build an artifact-only route from identities, never a renderer-supplied URL. */
export function artifactDownloadUrl(base: string, request: ArtifactDownloadRequest): string {
	if (!request || typeof request.sessionId !== "string" || !request.sessionId || request.sessionId.length > 256 || /[\\/\u0000-\u001f\u007f]/.test(request.sessionId) || [".", ".."].includes(request.sessionId)) throw new Error("Invalid artifact session.");
	if (typeof request.path !== "string" || request.path.length > 4096 || request.path.split("/").some(part => !part || part === "." || part === ".." || /[\\\u0000-\u001f\u007f]/.test(part))) throw new Error("Invalid artifact path.");
	if (request.version !== undefined && (!Number.isSafeInteger(request.version) || request.version < 1)) throw new Error("Invalid artifact version.");
	const query = new URLSearchParams({ source: "artifact", raw: "true" });
	if (request.version !== undefined) query.set("artifactVersion", String(request.version));
	return `${base}/api/v1/sessions/${encodeURIComponent(request.sessionId)}/preview/files/${request.path.split("/").map(encodeURIComponent).join("/")}?${query}`;
}

/** Stream to an exclusive sibling, publishing only a complete successful response. */
export async function saveArtifactDownload(url: string, destination: string, origin: string, options: {
	fetch?: typeof fetch;
	maxBytes?: number;
	signal?: AbortSignal;
} = {}): Promise<void> {
	const signal = options.signal ?? AbortSignal.timeout(10 * 60 * 1000);
	const maxBytes = options.maxBytes ?? MAX_ARTIFACT_DOWNLOAD_BYTES;
	const temporary = path.join(path.dirname(destination), `.ao-download-${randomUUID()}.part`);
	let response: Response | undefined;
	try {
		response = await (options.fetch ?? fetch)(url, { headers: { Origin: origin }, redirect: "error", signal });
		if (response.status !== 200 || !response.body) throw new Error(`Artifact download failed (HTTP ${response.status}).`);
		const size = Number(response.headers.get("content-length"));
		if (size > maxBytes) throw new Error("Artifact exceeds the 1 GiB download limit.");
		let received = 0;
		const limit = new Transform({
			transform(chunk: Buffer, _encoding, callback) {
				received += chunk.length;
				callback(received > maxBytes ? new Error("Artifact exceeds the 1 GiB download limit.") : null, chunk);
			},
		});
		await pipeline(Readable.fromWeb(response.body as Parameters<typeof Readable.fromWeb>[0]), limit, createWriteStream(temporary, { flags: "wx", mode: 0o600 }), { signal });
		await rename(temporary, destination);
	} finally {
		if (response?.body && !response.body.locked) await response.body.cancel().catch(() => {});
		await rm(temporary, { force: true });
	}
}
