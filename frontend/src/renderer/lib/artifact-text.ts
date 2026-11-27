/** Bounds on work per source view, page, and hover, rather than file size. */
export const HTML_INLINE_BYTES = 1024 * 1024;
export const HTML_INLINE_LINES = 25_000;
export const HTML_SOURCE_PAGE_BYTES = 64 * 1024;
export const ARTIFACT_EXCERPT_BYTES = 64 * 1024;

export function htmlHasManyLines(content: string): boolean {
	let line = 1;
	for (let offset = 0; offset < content.length; offset++) {
		const character = content.charCodeAt(offset);
		if ((character === 10 || (character === 13 && content.charCodeAt(offset + 1) !== 10) || character === 0x2028 || character === 0x2029) && ++line > HTML_INLINE_LINES) return true;
	}
	return false;
}

export async function readBoundedResponseBytes(response: Response, limit: number, skipBytes = 0): Promise<{ bytes: Uint8Array; size: number; truncated: boolean }> {
	if (!Number.isSafeInteger(limit) || limit <= 0 || !Number.isSafeInteger(skipBytes) || skipBytes < 0) throw new Error("Invalid response byte budget");
	if (!response.body) {
		const buffer = await response.arrayBuffer();
		const bytes = new Uint8Array(buffer);
		return { bytes: bytes.slice(skipBytes, skipBytes + limit), size: bytes.byteLength, truncated: bytes.byteLength > skipBytes + limit };
	}

	const reader = response.body.getReader();
	const chunks: Uint8Array[] = [];
	let total = 0;
	let keptBytes = 0;
	let skip = skipBytes;
	let truncated = false;
	try {
		while (true) {
			const { done, value: chunk } = await reader.read();
			if (done) break;
			total += chunk.byteLength;
			const skipped = Math.min(skip, chunk.byteLength);
			skip -= skipped;
			const value = chunk.subarray(skipped);
			const remaining = limit - keptBytes;
			if (value.byteLength > remaining) {
				if (remaining > 0) chunks.push(value.slice(0, remaining));
				truncated = true;
				await reader.cancel();
				break;
			}
			if (value.byteLength) chunks.push(value.slice());
			keptBytes += value.byteLength;
		}
	} finally { reader.releaseLock(); }

	const kept = chunks.reduce((sum, chunk) => sum + chunk.byteLength, 0);
	const bytes = new Uint8Array(kept);
	let offset = 0;
	for (const chunk of chunks) {
		bytes.set(chunk, offset);
		offset += chunk.byteLength;
	}
	return { bytes, size: total, truncated };
}

export function decodeArtifactText(bytes: Uint8Array, truncated: boolean): { binary: boolean; content: string } {
	if (bytes.includes(0)) return { binary: true, content: "" };
	try {
		return { binary: false, content: new TextDecoder("utf-8", { fatal: true }).decode(bytes) };
	} catch {
		if (truncated) {
			for (let trim = 1; trim < 4 && trim < bytes.byteLength; trim += 1) {
				try {
					return { binary: false, content: new TextDecoder("utf-8", { fatal: true }).decode(bytes.slice(0, bytes.byteLength - trim)) };
				} catch {
					// Invalid UTF-8 away from the bounded suffix is handled below as binary.
				}
			}
		}
		return { binary: true, content: "" };
	}
}
