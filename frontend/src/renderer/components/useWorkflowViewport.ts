import { useLayoutEffect, useRef, useState, type PointerEvent } from "react";
import { canMove } from "../lib/workflow-edits";
import type { FlowNode, Graph } from "../lib/workflow-graph";

type Position = { x: number; y: number; zoom: number };
// Ephemeral navigation belongs to the open document, outside its undo frames.
export type Viewports = {
	positions: Map<string, Position>;
	selections: Map<string, string>;
	main?: string;
	inspector?: boolean;
	fields?: { path: string; top: number };
	source?: { top: number; left: number; start: number; end: number };
};
export function newViewports(): Viewports {
	return { positions: new Map(), selections: new Map() };
}
type Gesture = {
	id: number;
	startX: number;
	startY: number;
	left: number;
	top: number;
	source?: FlowNode;
	active: boolean;
};

// Keep the document centre and top as the local origin. Extra scroll space
// allows panning even when the entire drawing fits in the viewport.
export function useWorkflowViewport(views: Viewports, path: string, graph: Graph, focusMode: boolean, move: (from: FlowNode, to: FlowNode) => void) {
	const viewport = useRef<HTMLDivElement>(null);
	const drawing = useRef<HTMLDivElement>(null);
	const gesture = useRef<Gesture | null>(null);
	const [drag, setDrag] = useState<{ source?: string; target?: string }>();
	const [width, setWidth] = useState(0);
	const [height, setHeight] = useState(0);
	const [zoom, setZoom] = useState(views.positions.get(path)?.zoom ?? 1);
	const position = useRef<Position>({ x: 0, y: 0, zoom: 1 });

	function restore() {
		const el = viewport.current!;
		const { x, y } = position.current;
		if (focusMode) {
			el.scrollTop = y;
			el.scrollLeft = 0;
			return;
		}
		el.scrollLeft = (el.scrollWidth - el.clientWidth) / 2 + x;
		el.scrollTop = el.clientHeight / 2 + y;
	}
	function remember() {
		const el = viewport.current!;
		const current = position.current;
		current.x = el.scrollLeft - (el.scrollWidth - el.clientWidth) / 2;
		current.y = el.scrollTop - (focusMode ? 0 : el.clientHeight / 2);
		views.positions.set(path, current);
	}
	function reveal(target: HTMLElement | null) {
		// A mode change can commit the saved zoom and measured size on
		// the next render. Reveal only against that destination layout.
		if (!target || !width || width !== viewport.current?.clientWidth ||
			height !== viewport.current.clientHeight || zoom !== position.current.zoom) return false;
		target.scrollIntoView?.({ block: "nearest", inline: "nearest" });
		// ResizeObserver can restore before the browser dispatches scroll.
		remember();
		return true;
	}
	function scale(factor: number, x = 0, y = 0) {
		const current = position.current;
		const next = Math.max(0.5, Math.min(2, factor));
		const ratio = next / current.zoom;
		current.x = (current.x + x) * ratio - x;
		current.y = (current.y + y) * ratio - y;
		current.zoom = next;
		setZoom(next);
		views.positions.set(path, current);
	}
	function fit(reset = false) {
		const el = viewport.current!;
		const picture = drawing.current!;
		const next = reset ? 1 : Math.min(1, el.clientWidth / picture.offsetWidth, (el.clientHeight - 44) / picture.offsetHeight);
		position.current.x = position.current.y = 0;
		scale(next);
		restore();
	}

	useLayoutEffect(() => {
		position.current = views.positions.get(path) ?? { x: 0, y: 0, zoom: 1 };
		setZoom(position.current.zoom);
		restore();
		return cancel;
	}, [path, views]);
	useLayoutEffect(() => {
		const el = viewport.current!;
		function resize() {
			setWidth(el.clientWidth);
			setHeight(el.clientHeight);
			restore();
		}
		resize();
		if (typeof ResizeObserver === "undefined") return;
		const observer = new ResizeObserver(resize);
		observer.observe(el);
		observer.observe(drawing.current!);
		return () => observer.disconnect();
	}, [focusMode]);
	useLayoutEffect(() => {
		// Inspector and preview transitions change both the lane layout and
		// viewport width. Discard obsolete horizontal offsets when it fits.
		if (width > 0 && position.current.zoom <= 1 && drawing.current!.scrollWidth <= width)
			position.current.x = 0;
		restore();
	}, [width, path]);
	useLayoutEffect(restore, [zoom]);
	useLayoutEffect(() => {
		if (focusMode) return;
		const el = viewport.current!;
		function wheel(e: WheelEvent) {
			if (!e.ctrlKey && !e.metaKey) return;
			e.preventDefault();
			const rect = el.getBoundingClientRect();
			scale(position.current.zoom * Math.exp(-e.deltaY * 0.003), e.clientX - rect.left - rect.width / 2, e.clientY - rect.top);
		}
		el.addEventListener("wheel", wheel, { passive: false });
		return () => el.removeEventListener("wheel", wheel);
	});

	function down(e: PointerEvent<HTMLDivElement>) {
		if (e.button !== 0 || !e.isPrimary || gesture.current) return;
		const target = e.target as Element;
		const handle = target.closest<HTMLElement>("[data-grip]");
		if (!handle && (focusMode || e.pointerType === "touch" || target.closest("button, [data-card], [role=menu]"))) return;
		const el = e.currentTarget;
		const source = handle ? graph.nodes.get(handle.dataset.grip!) : undefined;
		gesture.current = { id: e.pointerId, source, active: false, startX: e.clientX, startY: e.clientY, left: el.scrollLeft, top: el.scrollTop };
		el.setPointerCapture(e.pointerId);
	}
	function hit(e: PointerEvent<HTMLDivElement>) {
		const card = document.elementFromPoint(e.clientX, e.clientY)?.closest<HTMLElement>("[data-card]");
		return card && e.currentTarget.contains(card) ? graph.nodes.get(card.dataset.card!) : undefined;
	}
	function motion(e: PointerEvent<HTMLDivElement>) {
		const g = gesture.current;
		if (!g || e.pointerId !== g.id) return;
		const dx = e.clientX - g.startX, dy = e.clientY - g.startY;
		if (!g.active && Math.hypot(dx, dy) < 6) return;
		g.active = true;
		if (!g.source) {
			e.currentTarget.scrollLeft = g.left - dx;
			e.currentTarget.scrollTop = g.top - dy;
			if (!drag) setDrag({});
			return;
		}
		const target = hit(e);
		setDrag({ source: g.source.path, target: target && canMove(g.source, target) ? target.path : undefined });
	}
	function cancel() {
		gesture.current = null;
		setDrag(undefined);
	}
	function up(e: PointerEvent<HTMLDivElement>) {
		const g = gesture.current;
		if (!g || g.id !== e.pointerId) return;
		cancel();
		if (!g.active || !g.source || graph.nodes.get(g.source.path) !== g.source) return;
		const target = hit(e);
		if (target && canMove(g.source, target)) move(g.source, target);
	}
	return {
		drawing, zoom, width, height, reveal, scale, fit, drag, cancel,
		viewportProps: {
			ref: viewport, onScroll: remember, onPointerDown: down, onPointerMove: motion,
			onPointerUp: up, onLostPointerCapture: cancel, onPointerCancel: cancel,
		},
	};
}
