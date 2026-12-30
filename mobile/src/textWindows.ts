import { HostError, type PairedClient, type TextPreview } from "./client";

const limit = 96 * 1024;
const capacity = 4;
export type Frame = { text: string; next: number };
export interface TextSource {
	size: number;
	first?: Frame;
	read: (offset: number, signal: AbortSignal) => Promise<Frame>;
}

export function fileSource(api: PairedClient, first: TextPreview, size: number): TextSource {
	const { textSource } = first;
	function check(body: TextPreview, offset: number): Frame {
		const { text, next } = body;
		if (body.kind !== "text" || textSource !== undefined && (typeof textSource !== "string" || !textSource) || typeof text !== "string" || text.length > limit || /[\0\ud800-\udfff]/u.test(text) ||
			body.textSource !== textSource || body.size !== size || !Number.isSafeInteger(size) || size < 0 || size > 50 * 1048576 ||
			body.offset !== offset || next === undefined || next !== offset + new TextEncoder().encode(text).length ||
			next > size || next - offset > limit || body.truncated !== (next < size) ||
			next < size && (!textSource || next - offset < limit - 3))
			throw new HostError("previewText", 409);
		return { text, next };
	}
	return { size, first: check(first, 0), async read(offset, signal) {
		if (!textSource) throw new HostError("previewText", 409);
		const { body } = await api.read("previewText", { textSource, offset }, signal);
		signal.throwIfAborted();
		return check(body, offset);
	} };
}

// Inline evidence already arrived with its record. Index it in UTF-16,
// keeping the file and conversation byte cursors out of this path.
export function inlineSource(text: string): TextSource {
	const frame = (offset: number) => ({ text: text.slice(offset, offset + limit), next: Math.min(text.length, offset + limit) });
	return { size: text.length, first: frame(0), read: async offset => frame(offset) };
}

type Context = { fence?: string; literal?: boolean; columns?: number };
type Cursor = Context & { offset: number; skip: number };
export type Section = { index: number; text: string; prefix: string; literal?: boolean; columns?: number; next?: Cursor };

// Split between blocks, independently of the bridge boundary. A single
// huge block cannot force a huge parse. Carry open fences through blank
// lines, and leave exceptionally long unbroken lines selectable as text.
function split(text: string, end: boolean, context: Context) {
	let fence = context.fence;
	let start = 0, boundary = 0, lines = 0;
	const cut = (length: number, next: Context = {}) => ({ length, next });
	for (const match of text.matchAll(/\r\n?|\n/g)) {
		const after = match.index + match[0].length;
		if (after > 16384 || ++lines > 512) break;
		if (!end && after === text.length && match[0] === "\r") break;
		const line = text.slice(start, match.index);
		if (context.literal) return cut(after, { fence });
		const marker = /^ {0,3}(`{3,}|~{3,})(.*)$/.exec(line);
		if (fence) {
			if (marker && marker[1].startsWith(fence) && !marker[2].trim()) {
				fence = undefined;
				boundary = after;
			}
		} else if (marker && !(marker[1][0] === "`" && marker[2].includes("`"))) {
			boundary = start;
			fence = marker[1];
		} else if (!line.trim()) boundary = after;
		else if (/^ {0,3}#{1,6}\s/.test(line)) boundary = start;
		start = after;
		if (boundary && (boundary >= 8192 || lines >= 192)) return cut(boundary);
	}
	if (lines <= 512 && text.length <= 16384) {
		if (end) return cut(text.length);
		// Defer the last block until the next frame is available.
		return boundary ? cut(boundary) : undefined;
	}
	if (boundary) return cut(boundary);
	if (start) {
		// A table can be longer than a render section. Carry only the
		// column count, never retain or duplicate the header contents.
		let columns = context.columns;
		if (!fence && !columns) {
			const [header, delimiter] = text.split(/\r\n?|\n/, 2);
			if (header.includes("|") && delimiter?.includes("|")) {
				const cells = delimiter.trim().replace(/^\||\|$/g, "").split("|");
				if (cells.every(cell => /^\s*:?-+:?\s*$/.test(cell)) &&
					header.trim().replace(/^\||\|$/g, "").split(/(?<!\\)\|/).length === cells.length)
					columns = cells.length;
			}
		}
		return cut(start, { fence, columns });
	}
	const length = /[\ud800-\udbff\r]/.test(text[16383]) ? 16383 : 16384;
	return cut(length, { fence, literal: true });
}

// Only positions survive eviction. Rereading uses the exact same native
// snapshot or Chat token. At most two transport frames are cached.
export class TextWindows {
	private frames = new Map<number, Frame>();
	private positions: Cursor[] = [{ offset: 0, skip: 0 }];
	sections: Section[] = [];

	constructor(private source: TextSource) {
		if (source.first) {
			this.frames.set(0, source.first);
			const section = this.section(0).next();
			if (section.done) {
				this.sections.push(section.value);
				if (section.value.next) this.positions.push(section.value.next);
			}
		}
	}

	get full() { return this.sections.length === capacity; }

	private *section(index: number): Generator<number, Section, Frame> {
		const cursor = this.positions[index];
		let { offset, skip } = cursor;
		let text = "";
		const spans: { at: number; offset: number; skip: number }[] = [];
		for (;;) {
			const frame = this.frames.get(offset) ?? (yield offset);
			const before = text.length;
			spans.push({ at: before, offset, skip });
			text += frame.text.slice(skip, skip + 16385 - before);
			const end = frame.next === this.source.size && text.length - before === frame.text.length - skip;
			const part = split(text, end, cursor);
			if (part) {
				const span = spans.findLast(s => s.at <= part.length)!;
				const used = span.skip + part.length - span.at;
				const advance = span.offset === offset && used === frame.text.length;
				const next = end && part.length === text.length ? undefined : {
					...part.next, offset: advance ? frame.next : span.offset,
					skip: advance ? 0 : used,
				};
				return { index, text: text.slice(0, part.length), next,
					columns: cursor.columns, prefix: cursor.fence ? cursor.fence + "\n" : "", literal: cursor.literal || part.next.literal };
			}
			offset = frame.next;
			skip = 0;
		}
	}

	private async read(index: number, signal: AbortSignal) {
		signal.throwIfAborted();
		const reader = this.section(index);
		let step = reader.next();
		while (!step.done) {
			const frame = step.value === 0 && this.source.first || await this.source.read(step.value, signal);
			signal.throwIfAborted();
			if (this.frames.size >= 2) this.frames.delete(this.frames.keys().next().value!);
			this.frames.set(step.value, frame);
			step = reader.next(frame);
		}
		signal.throwIfAborted();
		if (step.value.next) this.positions[index + 1] = step.value.next;
		return step.value;
	}

	// Rebuild cursors from this snapshot's first frame, never from an
	// offset or token saved by the previous reader. Publish only once the
	// saved anchor can be measured, yielding between batches of cached data.
	async restore(index: number, signal: AbortSignal) {
		const restored: Section[] = [];
		const start = Math.min(this.positions.length - 1, Math.max(0, index + 1 - capacity));
		for (let i = start; i <= index; i++) {
			if (i > start && (i - start) % 8 === 0) await new Promise(resolve => setTimeout(resolve, 0));
			const section = await this.read(i, signal);
			restored.push(section);
			if (restored.length > capacity) restored.shift();
			if (!section.next) break;
		}
		signal.throwIfAborted();
		this.sections = restored;
	}

	async move(previous: boolean, signal: AbortSignal, canCommit?: () => boolean) {
		const current = this.sections;
		const index = previous ? current[0].index - 1 : (current.at(-1)?.index ?? -1) + 1;
		const result = await this.read(index, signal);
		signal.throwIfAborted();
		if (canCommit && !canCommit()) return;
		this.sections = previous ? [result, ...current.slice(0, capacity - 1)] : [...current.slice(1 - capacity), result];
	}
}
