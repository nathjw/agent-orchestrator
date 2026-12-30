import { expect, it, vi } from "vitest";
import { imageDetail, strips, visibleRegion } from "./imageDetail";
import type { PairedClient } from "./client";

const chart = { source: "pinned", width: 3600, height: 2400 };
const fit = { scale: 1, x: 0, y: 0 };
const zoom = { ...fit, scale: 5 };

it("selects source pixels using the actual fitted size, DPR and focal point", () => {
	expect(visibleRegion(chart, 900, 692, 663, fit, 1)).toBeUndefined();
	expect(visibleRegion(chart, 900, 692, 663, fit, 3)).toEqual({
		left: 0, top: 0, right: 3600, bottom: 2400, sample: 2,
	});
	expect(visibleRegion(chart, 900, 720, 600, { ...zoom, x: 80, y: -40 }, 1)).toEqual({
		left: 1360, top: 940, right: 2080, bottom: 1540, sample: 1,
	});
	expect(visibleRegion(chart, 3600, 720, 600, zoom, 4)).toBeUndefined();
});

it("bounds each decode and the whole visible frame for tall, wide and high-density displays", () => {
	for (const [width, height] of [[16384, 1700], [1300, 16384], [4000, 7500], [2248, 2480], [3600, 2400]]) {
		for (const scale of [1, 1.25, 1.5, 2, 3, 6]) {
			const region = visibleRegion({ ...chart, width, height }, Math.max(width, height) / 16, 900, 875, { ...fit, scale }, 4)!;
			const tiles = strips(region);
			let pixels = 0;
			for (const tile of tiles) {
				expect(tile.left >= 0 && tile.right <= width && tile.top >= 0 && tile.bottom <= height).toBe(true);
				const area = Math.ceil((tile.right - tile.left) / tile.sample) * Math.ceil((tile.bottom - tile.top) / tile.sample);
				expect(area).toBeLessThanOrEqual(2_560_000);
				pixels += area;
			}
			expect(pixels).toBeLessThanOrEqual(4_800_000);
		}
	}
});

it("debounces, recovers after a failed render and drops late results on host loss", async () => {
	vi.useFakeTimers();
	const stage = document.createElement("div");
	Object.defineProperties(stage, { clientWidth: { value: 692 }, clientHeight: { value: 663 } });
	const image = new Image();
	Object.defineProperty(image, "naturalWidth", { value: 900 });
	stage.append(image);
	const host = new AbortController();
	let finish!: (value: unknown) => void;
	const read = vi.fn().mockRejectedValueOnce(new Error("low memory")).mockImplementation(() =>
		new Promise(resolve => { finish = resolve; }));
	const api = { signal: host.signal, read } as unknown as PairedClient;
	const viewer = imageDetail(stage, image, chart, api);
	try {
		viewer.update(zoom, true);
		await vi.advanceTimersByTimeAsync(500);
		expect(read).not.toHaveBeenCalled();
		viewer.update(zoom, false);
		viewer.update({ ...zoom, y: 30 }, false);
		await vi.advanceTimersByTimeAsync(200);
		expect(read).toHaveBeenCalledTimes(1);
		expect(stage.firstChild).toBe(image);
		viewer.update(zoom, false);
		await vi.advanceTimersByTimeAsync(200);
		expect(read).toHaveBeenCalledTimes(2);
		host.abort();
		expect(read.mock.calls[1][2].aborted).toBe(true);
		finish({ body: { src: "https://appassets.androidplatform.net/preview/" + "a".repeat(36) } });
		await vi.runAllTimersAsync();
		expect(stage.children).toHaveLength(1);
	} finally {
		viewer.close();
		vi.useRealTimers();
	}
});
