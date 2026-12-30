import { useLayoutEffect, useRef, useState } from "react";
import { entryKey, type Entry } from "./inboxModel";

export const subjectOf = (e: Entry) => e.title || e.ref;
export const ownerOf = (e: Entry) => e.task ?? e.item ?? e.group;
export const actorOf = (e: Entry) => e.agent !== ownerOf(e) && e.agent !== subjectOf(e) && e.agent;

// A clamped WebView still returns ranges for the hidden text. Find the
// last character on line two that fits before the painted ellipsis.
function visibleTitle(title: HTMLElement, canvas: HTMLCanvasElement) {
	const text = title.firstChild;
	if (!(text instanceof Text) || title.scrollHeight <= title.clientHeight) return title.textContent ?? "";
	const bounds = title.getBoundingClientRect();
	const style = getComputedStyle(title);
	const context = canvas.getContext("2d")!;
	context.font = style.font;
	const end = bounds.right - context.measureText("…").width;
	const firstLine = bounds.top + parseFloat(style.lineHeight);
	const range = document.createRange();
	let low = 0, high = text.length;
	while (low < high) {
		const mid = (low + high) >>> 1;
		range.setStart(text, mid);
		range.setEnd(text, mid + 1);
		const rect = range.getBoundingClientRect();
		const center = (rect.top + rect.bottom) / 2;
		if (center < firstLine || center < bounds.bottom && rect.right <= end + .01) low = mid + 1;
		else high = mid;
	}
	return text.data.slice(0, low).trimEnd() + "…";
}

function ownerCues(owners: string[]) {
	const cues = new Map<string, string>();
	const used = new Set(owners.filter(id => id.length <= 16));
	for (const owner of owners.sort()) {
		if (owner.length <= 16) {
			cues.set(owner, owner);
			continue;
		}
		const short = owner.slice(0, 6) + "…" + owner.slice(-6);
		let cue = short;
		for (let i = 2; used.has(cue); i++) cue = short + " " + i;
		used.add(cue);
		cues.set(owner, cue);
	}
	return cues;
}

type Cue = { owner?: string; pr?: string };
export type InboxHint = Cue & { title: (el: HTMLElement | null) => void };
function measure(rows: Entry[], titles: Map<string, HTMLElement>) {
	const canvas = document.createElement("canvas");
	const groups = new Map<string, Entry[]>();
	const cues: Record<string, Cue> = {};
	for (const row of rows) {
		const key = entryKey(row);
		const title = titles.get(key);
		if (!title) continue;
		const visible = visibleTitle(title, canvas).replace(/\s+/g, " ").trim();
		const refs = subjectOf(row).match(/#\d+/g);
		const pr = "#" + row.number;
		if (row.number && !(refs?.length === 1 && refs[0] === pr && visible.includes(pr))) cues[key] = { pr: "PR " + pr };
		if (!ownerOf(row)) continue;
		const group = groups.get(visible) ?? [];
		group.push(row);
		groups.set(visible, group);
	}
	for (const group of groups.values()) {
		const owners = new Set(group.map(row => ownerOf(row)!));
		if (owners.size < 2) continue;
		const short = ownerCues([...owners]);
		// Avoid repeating an ID where an agent or PR already identifies
		// just one owner in this group.
		const existing = new Map<string, Set<string>>();
		for (const row of group) {
			for (const hint of [actorOf(row), cues[entryKey(row)]?.pr]) {
				if (!hint) continue;
				const matches = existing.get(hint) ?? new Set();
				matches.add(ownerOf(row)!);
				existing.set(hint, matches);
			}
		}
		for (const row of group) {
			const key = entryKey(row);
			if ([actorOf(row), cues[key]?.pr].some(hint => hint && existing.get(hint)?.size === 1)) continue;
			cues[key] = { ...cues[key], owner: short.get(ownerOf(row)!) };
		}
	}
	return cues;
}

// One observer for the loaded window. Metadata never changes title width.
export function useInboxTitles(rows: Entry[], scale: number) {
	const titles = useRef(new Map<string, HTMLElement>());
	const [cues, set] = useState<Record<string, Cue>>({});
	useLayoutEffect(() => {
		const update = () => {
			const next = measure(rows, titles.current);
			set(old => JSON.stringify(old) === JSON.stringify(next) ? old : next);
		};
		update();
		if (typeof ResizeObserver === "undefined") return;
		const observer = new ResizeObserver(update);
		for (const title of titles.current.values()) observer.observe(title);
		document.fonts?.addEventListener("loadingdone", update);
		return () => {
			observer.disconnect();
			document.fonts?.removeEventListener("loadingdone", update);
		};
	}, [rows, scale]);
	return (key: string) => ({ ...cues[key], title: (el: HTMLElement | null) => {
		if (el) titles.current.set(key, el);
		else titles.current.delete(key);
	} });
}
