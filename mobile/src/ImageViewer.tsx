import { useLayoutEffect, useRef, type PointerEvent } from "react";
import { Sheet } from "./Surface";
import { WorkspaceIcon } from "./WorkspaceIcon";

type Point = { x: number; y: number };
const origin = { x: 0, y: 0 };
const fit = { ...origin, scale: 1 };
const bound = (value: number, limit: number) => Math.min(limit, Math.max(-limit, value));

// The same HTMLImageElement moves into and out of this dialog. Its native
// ticket has already been consumed. Only transform the fitted raster.
export function ImageViewer({ image, name, close }: { image: HTMLImageElement; name: string; close: () => void }) {
	const area = useRef<HTMLDivElement>(null);
	const view = useRef(fit);
	const fingers = useRef(new Map<number, Point>());
	const tap = useRef<(Point & { time: number }) | undefined>(undefined);
	const down = useRef<Point | undefined>(undefined);
	function reset() {
		view.current = fit;
		image.style.removeProperty("transform");
	}
	function zoom(requested: number, from = origin, to = from) {
		const { clientWidth: w, clientHeight: h } = area.current!;
		if (!w || !h || !image.naturalWidth) return;
		const ratio = Math.min(w / image.naturalWidth, h / image.naturalHeight);
		const scale = Math.min(6, Math.max(1, requested));
		if (scale === 1) return reset();
		const previous = view.current;
		const change = scale / previous.scale;
		const x = bound(to.x + (previous.x - from.x) * change, Math.max(0, (image.naturalWidth * ratio * scale - w) / 2));
		const y = bound(to.y + (previous.y - from.y) * change, Math.max(0, (image.naturalHeight * ratio * scale - h) / 2));
		view.current = { scale, x, y };
		image.style.transform = `translate(${x}px, ${y}px) scale(${scale})`;
	}
	function cancel() {
		fingers.current.clear();
		down.current = tap.current = undefined;
	}
	useLayoutEffect(() => {
		const stage = area.current!;
		stage.replaceChildren(image);
		reset();
		const observer = new ResizeObserver(() => { cancel(); zoom(view.current.scale); });
		observer.observe(stage);
		window.addEventListener("ao-background", cancel);
		return () => {
			window.removeEventListener("ao-background", cancel);
			observer.disconnect();
			cancel();
			reset();
		};
	}, [image]);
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
		if (!fingers.current.delete(e.pointerId) || !down.current) return;
		const next = point(e);
		down.current = undefined;
		if (tap.current && e.timeStamp - tap.current.time < 330 && distance(next, tap.current) < 32) {
			tap.current = undefined;
			zoom(view.current.scale === 1 ? 2 : 1, next);
		} else tap.current = { ...next, time: e.timeStamp };
	}
	return <Sheet title={name} panel="media" close={close} tools={
		<button className="ghost" aria-label="Fit image" onClick={reset}><WorkspaceIcon name="fit" /></button>}>
		<div className="image-stage" ref={area} onPointerDown={start} onPointerMove={move} onPointerUp={end}
			onLostPointerCapture={event => { if (fingers.current.has(event.pointerId)) cancel(); }} onPointerCancel={cancel} />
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
