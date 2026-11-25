import type { components } from "../../api/schema";
export type ContextView = components["schemas"]["SessionContextResponse"];
export type TimelineView = components["schemas"]["SessionTimelineResponse"];
export type TimelineItem = components["schemas"]["InspectionTimelineItem"];
export type UsagePoint = components["schemas"]["InspectionUsagePoint"];
export type Category = { name: string; tokens: number; color: string; free: boolean };
const colors = ["bg-blue-400", "bg-violet-400", "bg-emerald-400", "bg-amber-400", "bg-rose-400", "bg-cyan-400", "bg-slate-400"];
// Only named provider token counts become slices; bytes and percentages are
// never converted to token counts. SDKs may call this field tokens or tokenCount.
export function contextCategories(raw: unknown): Category[] {
	if (!raw || typeof raw !== "object") return [];
	const categories = (raw as Record<string, unknown>).categories;
	const entries: Array<[string, unknown]> = Array.isArray(categories)
		? categories.map((value, i) => [String(i), value])
		: categories && typeof categories === "object"
			? Object.entries(categories)
			: [];
	return entries
		.flatMap(([key, value], i) => {
			const record = value && typeof value === "object" ? (value as Record<string, unknown>) : undefined;
			if (record?.isDeferred === true || record?.kind === "deferred") return [];
			const tokens = typeof value === "number" ? value : (record?.tokens ?? record?.tokenCount);
			const name = record?.name ?? record?.label ?? key;
			const free = record?.kind === "free" || /^free\b/i.test(String(name));
			return typeof tokens === "number" && Number.isFinite(tokens) && tokens >= 0
				? [{ name: String(name), tokens, free, color: free ? "bg-muted-foreground/15" : colors[i % colors.length]! }]
				: [];
		})
		.sort((a, b) => Number(a.free) - Number(b.free) || b.tokens - a.tokens);
}
export function timelineRange(items: TimelineItem[], now: number) {
	const starts = items.map((item) => Date.parse(item.startedAt)).filter(Number.isFinite);
	const ends = items.map((item) => (item.endedAt ? Date.parse(item.endedAt) : now)).filter(Number.isFinite);
	const start = starts.length ? Math.min(...starts) : now;
	return { start, end: Math.max(start + 1000, ...ends) };
}
export function visibleTimeline(items: TimelineItem[], expanded: ReadonlySet<string>, filter: string) {
	const byId = new Map(items.map((item) => [item.id, item]));
	const matches = (item: TimelineItem) =>
		!filter || `${item.title} ${item.kind} ${item.text ?? ""}`.toLowerCase().includes(filter.toLowerCase());
	const ancestorsOpen = (item: TimelineItem, seen = new Set<string>()): boolean => {
		if (!item.parentId || !byId.has(item.parentId)) return true;
		if (seen.has(item.id)) return false;
		seen.add(item.id);
		return expanded.has(item.parentId) && ancestorsOpen(byId.get(item.parentId)!, seen);
	};
	const children = new Map<string, TimelineItem[]>();
	const roots: TimelineItem[] = [];
	for (const item of items) {
		if (item.parentId && byId.has(item.parentId)) {
			const group = children.get(item.parentId) ?? [];
			group.push(item);
			children.set(item.parentId, group);
		} else roots.push(item);
	}
	const out: Array<{ item: TimelineItem; depth: number; children: number }> = [];
	const visit = (item: TimelineItem, depth: number, seen: Set<string>) => {
		if (seen.has(item.id)) return;
		const next = new Set(seen).add(item.id);
		if ((filter && matches(item)) || (!filter && ancestorsOpen(item)))
			out.push({ item, depth, children: children.get(item.id)?.length ?? 0 });
		for (const child of children.get(item.id) ?? []) visit(child, depth + 1, next);
	};
	for (const item of roots) visit(item, 0, new Set());
	return out;
}
export function durationLabel(milliseconds: number) {
	const seconds = Math.max(0, Math.round(milliseconds / 1000));
	return seconds < 60
		? `${seconds}s`
		: seconds < 3600
			? `${Math.floor(seconds / 60)}m ${seconds % 60}s`
			: `${Math.floor(seconds / 3600)}h ${Math.floor(seconds / 60) % 60}m`;
}
