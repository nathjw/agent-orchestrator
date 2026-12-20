import { createHash } from "node:crypto";
import { existsSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { setTimeout as delay } from "node:timers/promises";

function sha256(bytes) {
	return createHash("sha256").update(bytes).digest("hex");
}

export async function downloadArchive(source, archive, request = fetch) {
	if (existsSync(archive) && sha256(readFileSync(archive)) === source.sha256) return;
	rmSync(archive, { force: true });
	const urls = source.mirrors ? [source.url, ...source.mirrors] : Array(3).fill(source.url);
	const part = `${archive}.part-${process.pid}`;
	for (const [attempt, url] of urls.entries()) {
		if (attempt > 0 && url === urls[attempt - 1]) await delay(attempt * 1000);
		console.log(`Downloading ${url}...`);
		let bytes;
		try {
			const response = await request(url, {
				headers: { "Accept-Encoding": "identity" },
				signal: AbortSignal.timeout(30_000),
			});
			if (!response.ok) throw new Error(`HTTP ${response.status}`);
			bytes = Buffer.from(await response.arrayBuffer());
			const actual = sha256(bytes);
			if (actual !== source.sha256) throw new Error(`sha256 mismatch: expected ${source.sha256}, got ${actual}`);
		} catch (error) {
			const message = `failed to download ${url}: ${error.message}`;
			if (attempt === urls.length - 1) throw new Error(message, { cause: error });
			console.warn(message);
			continue;
		}
		try {
			writeFileSync(part, bytes);
			renameSync(part, archive);
		} finally {
			rmSync(part, { force: true });
		}
		return;
	}
}
