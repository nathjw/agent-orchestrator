import { rasterUrl, type ImageRegion, type ImageSource, type PairedClient } from "./client";

export type DetailSource = Pick<ImageSource, "width" | "height"> & {
	source: string | ((signal: AbortSignal) => Promise<string>);
};
type View = { x: number; y: number; scale: number };
type Frame = { region: ImageRegion; layer: HTMLDivElement };
const pixels = (r: ImageRegion) => Math.ceil((r.right - r.left) / r.sample) * Math.ceil((r.bottom - r.top) / r.sample);

// Source coordinates are independent of the rounded dimensions of the overview.
// Two sequential strips can serve a dense inner display without a full-size decode.
export function visibleRegion(source: DetailSource, previewSide: number, w: number, h: number, view: View, dpr: number) {
	const { width, height } = source;
	const ratio = Math.min(w / width, h / height) * view.scale;
	const side = Math.max(width, height);
	if (!ratio || !previewSide || ratio * dpr * side <= previewSide) return;
	const region = {
		left: Math.max(0, Math.floor(width / 2 - (w / 2 + view.x) / ratio)),
		right: Math.min(width, Math.ceil(width / 2 + (w / 2 - view.x) / ratio)),
		top: Math.max(0, Math.floor(height / 2 - (h / 2 + view.y) / ratio)),
		bottom: Math.min(height, Math.ceil(height / 2 + (h / 2 - view.y) / ratio)),
		sample: 1,
	};
	while (region.sample * 2 * ratio * dpr <= 1 || pixels(region) > 4_800_000) region.sample *= 2;
	if (side / region.sample <= previewSide || region.sample > 64) return;
	return region;
}

export function strips(region: ImageRegion) {
	if (pixels(region) <= 2_560_000) return [region];
	const { top, bottom, left, right, sample } = region;
	if (bottom - top > right - left) {
		const mid = top + Math.floor((bottom - top) / (2 * sample)) * sample;
		return [{ ...region, bottom: mid }, { ...region, top: mid }];
	}
	const mid = left + Math.floor((right - left) / (2 * sample)) * sample;
	return [{ ...region, right: mid }, { ...region, left: mid }];
}

export function imageDetail(stage: HTMLElement, image: HTMLImageElement, source: DetailSource, api: PairedClient) {
	// Share a renewed native snapshot across gestures. Cancelling one crop
	// must not release the source needed by the next one.
	const owner = new AbortController();
	let renewed: Promise<string> | undefined;
	let frame: Frame | undefined;
	let timer: number | undefined;
	let pending: AbortController | undefined;
	function cancel() {
		clearTimeout(timer);
		pending?.abort();
		pending = undefined;
	}
	function release(layer: HTMLDivElement) {
		layer.remove();
		for (const tile of layer.querySelectorAll("img")) tile.removeAttribute("src");
	}
	function clear() {
		cancel();
		if (frame) release(frame.layer);
		frame = undefined;
	}
	function place({ layer, region }: Frame, view: View) {
		const w = stage.clientWidth, h = stage.clientHeight;
		const ratio = Math.min(w / source.width, h / source.height) * view.scale;
		const x = w / 2 + view.x + (region.left - source.width / 2) * ratio;
		const y = h / 2 + view.y + (region.top - source.height / 2) * ratio;
		layer.style.transform = `translate(${x}px, ${y}px)`;
		layer.style.width = (region.right - region.left) * ratio + "px";
		layer.style.height = (region.bottom - region.top) * ratio + "px";
	}
	async function load(region: ImageRegion, view: View) {
		const controller = pending = new AbortController();
		const { signal } = controller;
		const layer = document.createElement("div");
		layer.className = "image-detail";
		const discard = () => release(layer);
		signal.addEventListener("abort", discard, { once: true });
		try {
			const token = typeof source.source === "string" ? source.source :
				await (renewed ??= source.source(owner.signal).catch(error => { renewed = undefined; throw error; }));
			if (signal.aborted || api.signal.aborted) return;
			for (const part of strips(region)) {
				const { body } = await api.read("imageRegion", { source: token, ...part }, signal);
				if (signal.aborted || api.signal.aborted || !rasterUrl(body.src)) return;
				const tile = new Image();
				tile.alt = "";
				tile.src = body.src;
				layer.append(tile);
				await tile.decode();
				if (signal.aborted || api.signal.aborted || !tile.naturalWidth) return;
				const width = region.right - region.left, height = region.bottom - region.top;
				tile.style.left = 100 * (part.left - region.left) / width + "%";
				tile.style.top = 100 * (part.top - region.top) / height + "%";
				tile.style.width = 100 * (part.right - part.left) / width + "%";
				tile.style.height = 100 * (part.bottom - part.top) / height + "%";
			}
			// Commit only a fully decoded frame. The opaque stage colour under
			// it replaces the overview even where the source is transparent.
			const next = { layer, region };
			place(next, view);
			signal.removeEventListener("abort", discard);
			if (frame) release(frame.layer);
			stage.append(layer);
			frame = next;
		} catch {
			// Keep the last good pixels. The next gesture can retry.
		} finally {
			if (pending === controller) pending = undefined;
			controller.abort();
		}
	}
	function update(view: View, moving: boolean) {
		cancel();
		if (api.signal.aborted) return clear();
		if (frame) place(frame, view);
		if (moving) return;
		const side = Math.max(image.naturalWidth, image.naturalHeight);
		const next = visibleRegion(source, side, stage.clientWidth, stage.clientHeight, view, window.devicePixelRatio);
		if (!next) return clear();
		const r = frame?.region;
		if (r && r.sample <= next.sample && r.left <= next.left && r.top <= next.top &&
			r.right >= next.right && r.bottom >= next.bottom) return;
		timer = window.setTimeout(() => void load(next, view), 140);
	}
	api.signal.addEventListener("abort", clear);
	return { update, clear, close() { owner.abort(); api.signal.removeEventListener("abort", clear); clear(); } };
}
