import { describe, expect, it } from "vitest";
import { contextCategories, timelineRange, visibleTimeline, durationLabel, type TimelineItem } from "./inspection-model";
const item = (id: string, parentId?: string): TimelineItem => ({
	id,
	parentId,
	kind: parentId ? "command" : "request",
	title: id,
	status: "completed",
	startedAt: "2026-11-25T00:00:00Z",
	endedAt: "2026-11-25T00:00:10Z",
	truncated: false,
});
describe("inspection presentation", () => {
	it("accepts measured categories without inventing byte-based token counts", () => {
		expect(
			contextCategories({
				categories: [
					{ name: "Messages", tokens: 20 },
					{ name: "System", tokens: 10 },
					{ name: "Opaque", bytes: 100000 },
					{ name: "Bad", tokens: -1 },
				],
			}).map((c) => [c.name, c.tokens]),
		).toEqual([
			["Messages", 20],
			["System", 10],
		]);
	});
	it("puts unused context last and excludes deferred capacity from allocation", () => {
		const categories = contextCategories({
			categories: [
				{ name: "Free space", tokens: 900, kind: "free" },
				{ name: "Deferred tools", tokens: 400, isDeferred: true },
				{ name: "Messages", tokens: 100 },
			],
		});
		expect(categories.map((c) => c.name)).toEqual(["Messages", "Free space"]);
		expect(categories[1]?.color).toBe("bg-muted-foreground/15");
	});
	it("keeps hierarchy compact until a request is expanded and finds hidden children", () => {
		const items = [item("request"), item("tool", "request"), item("child", "tool")];
		expect(visibleTimeline(items, new Set(), "").map((r) => r.item.id)).toEqual(["request"]);
		expect(visibleTimeline(items, new Set(["request"]), "").map((r) => r.item.id)).toEqual(["request", "tool"]);
		expect(visibleTimeline(items, new Set(["request", "tool"]), "").map((r) => r.depth)).toEqual([0, 1, 2]);
		expect(visibleTimeline(items, new Set(), "child").map((r) => r.item.id)).toEqual(["child"]);
	});
	it("handles cyclic foreign metadata without recursive hangs", () => {
		expect(visibleTimeline([item("a", "b"), item("b", "a")], new Set(["a", "b"]), "")).toEqual([]);
	});
	it("distinguishes an ongoing interval and formats elapsed time", () => {
		const open = { ...item("request"), endedAt: undefined };
		expect(timelineRange([open], Date.parse("2026-11-25T00:02:00Z")).end).toBe(Date.parse("2026-11-25T00:02:00Z"));
		expect(durationLabel(120000)).toBe("2m 0s");
	});
});
