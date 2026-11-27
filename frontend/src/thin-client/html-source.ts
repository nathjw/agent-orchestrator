import { decodeArtifactText, HTML_SOURCE_PAGE_BYTES, readBoundedResponseBytes } from "../renderer/lib/artifact-text";

/** A source section holds at most 64 KiB plus the tail of one UTF-8 character. */
export async function readHtmlSourcePage(response: Response, page: number) {
	const offset = page * HTML_SOURCE_PAGE_BYTES;
	const range = /^bytes (\d+)-(\d+)\/(\d+|\*)$/.exec(response.headers.get("content-range") ?? "");
	if (!response.ok || !Number.isSafeInteger(offset) || offset < 0 || (response.status === 206 && (!range || Number(range[1]) !== offset || Number(range[2]) < offset || Number(range[2]) > offset + HTML_SOURCE_PAGE_BYTES + 2))) {
		await response.body?.cancel();
		throw new Error("Unable to load this section.");
	}
	// ServeContent supports ranges. A host that ignores Range can still be read
	// with bounded memory: discard the preceding bytes instead of retaining them.
	const { bytes, size, truncated } = await readBoundedResponseBytes(response, HTML_SOURCE_PAGE_BYTES + 3, response.status === 206 ? 0 : offset);
	let start = 0;
	if (offset) while (start < bytes.length && (bytes[start] & 0xc0) === 0x80) start++;
	let end = Math.min(HTML_SOURCE_PAGE_BYTES, bytes.length);
	while (end < bytes.length && (bytes[end] & 0xc0) === 0x80) end++;
	const decoded = decodeArtifactText(bytes.subarray(start, end), false);
	const announced = Number(response.headers.get("content-length"));
	const total = response.status === 206 && range && range[3] !== "*" ? Number(range[3])
		: response.status !== 206 && announced > 0 ? announced : undefined;
	const hasNext = total !== undefined ? offset + end < total
		: truncated || size > (response.status === 206 ? 0 : offset) + end;
	return { ...decoded, hasNext };
}
