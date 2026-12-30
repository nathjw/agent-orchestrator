import { useLayoutEffect, useRef, type RefObject, type PointerEvent } from "react";
import { Minimize2, MoreHorizontal } from "lucide-react";
import type { PairedClient } from "./client";
import { imageDetail, type DetailSource } from "./imageDetail";
import { Sheet } from "./Surface";
import { WorkspaceIcon } from "./WorkspaceIcon";

type Point = { x: number; y: number };
const origin = { x: 0, y: 0 };
export type ImagePosition = { view?: Point & { scale: number }; fitted?: number };
const fit = { ...origin, scale: 1 };
const bound = (value: number, limit: number) => Math.min(limit, Math.max(-limit, value));

// The original image stays mounted beneath optional regions. Moving it back
// to the reader never reuses the single-use overview ticket.
export function ImageViewer({ image, name, close, api, detail, actions, position, menuAnchor }: {
	image: HTMLImageElement; name: string; close: () => void;
	api?: PairedClient; detail?: DetailSource; actions?: () => void; position?: ImagePosition; menuAnchor?: RefObject<HTMLButtonElement | null>;
}) {
	const refinement = useRef<ReturnType<typeof imageDetail> | undefined>(undefined);
	const fitted = useRef(0);
	const area = useRef<HTMLDivElement>(null);
	const view = useRef(fit);
	const fingers = useRef(new Map<number, Point>());
	const tap = useRef<(Point & { time: number }) | undefined>(undefined);
	const down = useRef<Point | undefined>(undefined);
	function update() {
		refinement.current?.update(view.current, fingers.current.size > 0);
	}
	function reset() {
		view.current = fit;
		image.style.removeProperty("transform");
		update();
	}
	function zoom(requested: number, from = origin, to = from) {
		const { clientWidth: w, clientHeight: h } = area.current!;
		if (!w || !h || !image.naturalWidth) return;
		const width = detail?.width ?? image.naturalWidth, height = detail?.height ?? image.naturalHeight;
		const ratio = Math.min(w / width, h / height);
		const scale = Math.min(6, Math.max(1, requested));
		if (scale === 1) return reset();
		const previous = view.current;
		const change = scale / previous.scale;
		const x = bound(to.x + (previous.x - from.x) * change, Math.max(0, (width * ratio * scale - w) / 2));
		const y = bound(to.y + (previous.y - from.y) * change, Math.max(0, (height * ratio * scale - h) / 2));
		view.current = { scale, x, y };
		image.style.transform = `translate(${x}px, ${y}px) scale(${scale})`;
		update();
	}
	function cancel() {
		fingers.current.clear();
		down.current = tap.current = undefined;
	}
	useLayoutEffect(() => {
		const stage = area.current!;
		stage.replaceChildren(image);
		// DocumentsUI retires the raster. Restore only the transform belonging
		// to this expansion after its original has been verified again.
		view.current = position?.view ?? fit;
		fitted.current = position?.fitted ?? 0;
		let bounds: DOMRect | undefined;
		function resize() {
			// The initial ResizeObserver callback or a repeated Android inset
			// notification can arrive mid-pinch without moving the stage.
			const next = stage.getBoundingClientRect();
			if (bounds && (bounds.x !== next.x || bounds.y !== next.y ||
				bounds.width !== next.width || bounds.height !== next.height)) cancel();
			bounds = next;
			const w = stage.clientWidth, h = stage.clientHeight;
			if (!w || !h || !image.naturalWidth) return;
			const width = detail?.width ?? image.naturalWidth, height = detail?.height ?? image.naturalHeight;
			const ratio = Math.min(w / width, h / height);
			if (detail) {
				image.style.width = width * ratio + "px";
				image.style.height = height * ratio + "px";
				image.style.objectFit = "fill";
			}
			const change = fitted.current ? ratio / fitted.current : 1;
			fitted.current = ratio;
			// Keep the same source point at the viewport centre across a fold.
			const { x, y, scale } = view.current;
			view.current = { x: x * change, y: y * change, scale };
			zoom(scale);
		}
		function background() {
			cancel();
			refinement.current?.clear();
		}
		const observer = new ResizeObserver(resize);
		observer.observe(stage);
		image.addEventListener("load", resize);
		window.addEventListener("resize", resize);
		window.addEventListener("ao-window", resize);
		window.addEventListener("ao-background", background);
		resize();
		return () => {
			image.removeEventListener("load", resize);
			window.removeEventListener("resize", resize);
			window.removeEventListener("ao-window", resize);
			window.removeEventListener("ao-background", background);
			observer.disconnect();
			cancel();
			if (position) {
				position.view = view.current;
				position.fitted = fitted.current;
			}
			view.current = fit;
			image.removeAttribute("style");
		};
	}, [image, detail?.width, detail?.height, position]);
	useLayoutEffect(() => {
		if (!detail || !api) return;
		refinement.current = imageDetail(area.current!, image, detail, api);
		update();
		return () => {
			refinement.current?.close();
			refinement.current = undefined;
		};
	}, [image, detail, api]);
	function point(e: PointerEvent) {
		const box = area.current!.getBoundingClientRect();
		return { x: e.clientX - box.x - box.width / 2, y: e.clientY - box.y - box.height / 2 };
	}
	const distance = (a: Point, b: Point) => Math.hypot(a.x - b.x, a.y - b.y);
	function focus() {
		const [a, b] = fingers.current.values();
		return b ? { center: { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 }, span: Math.max(1, distance(a, b)) }
			: { center: a, span: 1 };
	}
	function start(e: PointerEvent) {
		if (e.button !== 0) return;
		e.currentTarget.setPointerCapture(e.pointerId);
		fingers.current.set(e.pointerId, point(e));
		update();
		if (fingers.current.size === 1) down.current = point(e);
		else down.current = tap.current = undefined;
	}
	function move(e: PointerEvent) {
		if (!fingers.current.has(e.pointerId)) return;
		const from = focus();
		const next = point(e);
		if (down.current && distance(down.current, next) > 8) down.current = tap.current = undefined;
		fingers.current.set(e.pointerId, next);
		const to = focus();
		zoom(view.current.scale * to.span / from.span, from.center, to.center);
	}
	function end(e: PointerEvent) {
		if (!fingers.current.delete(e.pointerId)) return;
		update();
		if (!down.current) return;
		const next = point(e);
		down.current = undefined;
		if (tap.current && e.timeStamp - tap.current.time < 330 && distance(next, tap.current) < 32) {
			tap.current = undefined;
			zoom(view.current.scale === 1 ? 2 : 1, next);
		} else tap.current = { ...next, time: e.timeStamp };
	}
	const fitButton = <button className={actions ? "media-fit" : "ghost"} aria-label="Fit image" onClick={reset}>
		<WorkspaceIcon name="fit" /></button>;
	return <Sheet title={name} panel={actions ? "image" : "media"} close={close} tools={actions ? <>
		<button className="ghost" aria-label="Exit full screen" onClick={close}><Minimize2 /></button>
		<button className="ghost" aria-label="File actions" ref={menuAnchor} onClick={actions}><MoreHorizontal /></button>
	</> : fitButton}>
		<div className="image-stage" ref={area} onPointerDown={start} onPointerMove={move} onPointerUp={end}
			onLostPointerCapture={event => { if (fingers.current.has(event.pointerId)) { cancel(); update(); } }}
			onPointerCancel={() => { cancel(); update(); }} />
		{actions && fitButton}
		<button className="media-zoom" aria-label="Zoom image" aria-keyshortcuts="+ - 0"
			onClick={() => zoom(view.current.scale >= 6 ? 1 : view.current.scale * 2)}
			onKeyDown={event => {
				const directions: Record<string, Point> = { ArrowLeft: { x: 48, y: 0 }, ArrowRight: { x: -48, y: 0 },
					ArrowUp: { x: 0, y: 48 }, ArrowDown: { x: 0, y: -48 } };
				const direction = directions[event.key];
				if (direction) zoom(view.current.scale, origin, direction);
				else if (event.key === "+" || event.key === "=") zoom(view.current.scale * 1.5);
				else if (event.key === "-") zoom(view.current.scale / 1.5);
				else if (event.key === "0") reset();
				else return;
				event.preventDefault();
			}}>Zoom image</button>
	</Sheet>;
}
