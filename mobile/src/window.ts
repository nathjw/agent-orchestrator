import { useLayoutEffect, useState, type CSSProperties } from "react";

interface Hinge { vertical: boolean; start: number; end: number }
interface Metrics { scale: number; ime: boolean; hour24?: boolean; reportBeside?: boolean; hinge?: Hinge | null }
declare global {
	interface Window { aoWindow?: Metrics }
}

export function measure(width: number, height: number, ratio: number, metrics?: Metrics) {
	const scale = metrics?.scale || 1;
	const hinge = metrics?.hinge;
	const length = hinge?.vertical ? width : height;
	const start = (hinge?.start ?? 0) / ratio;
	const end = (hinge?.end ?? 0) / ratio;
	const separated = !!hinge && start < length && end > 0;
	const horizontal = separated && !hinge.vertical;
	const min = (horizontal ? 250 : 330) * scale;
	const fits = separated ? Math.min(start, length - end) >= min : width >= 2 * min;
	const split = fits && height >= 250 * scale && width >= 300 * scale;
	// Single panes, dialogs and chrome stay entirely in the larger region.
	const leading = start >= length - end;
	const safe: CSSProperties = !separated ? {} : horizontal
		? { height: leading ? start : length - end, top: leading ? 0 : end }
		: { width: leading ? start : length - end, left: leading ? 0 : end };
	const grid: CSSProperties = separated && split ? {
		[horizontal ? "gridTemplateRows" : "gridTemplateColumns"]: horizontal ? "calc(" + start + "px - var(--bar)) 1fr" : start + "px 1fr",
		gap: end - start,
	} : {};
	// A book can have a wider trailing pane. Anchor navigation on the
	// leading side whenever both panes are usable.
	const drawerSafe = separated && split && !horizontal ? { left: 0, width: start } : safe;
	// A spanning frame keeps its header above a horizontal hinge, even
	// when the larger region used for ordinary sheets is below it.
	const spanningHeader = horizontal ? { top: 0, height: start } : safe;
	return { safe, drawerSafe, spanningHeader, grid, reportBeside: !!metrics?.reportBeside, width: Number(safe.width) || width, split, horizontal, separated, scale, ime: !!metrics?.ime,
		short: (Number(safe.height) || height) < 410 * scale };
}

function current() {
	return measure(window.innerWidth, window.innerHeight, window.devicePixelRatio || 1, window.aoWindow);
}

export function useWindow() {
	const [size, setSize] = useState(current);
	useLayoutEffect(() => {
		const resize = () => {
			const next = current();
			document.documentElement.style.fontSize = next.scale * 100 + "%";
			setSize(next);
		};
		resize();
		window.addEventListener("resize", resize);
		window.addEventListener("ao-window", resize);
		return () => {
			window.removeEventListener("resize", resize);
			window.removeEventListener("ao-window", resize);
		};
	}, []);
	return size;
}

// A list, a companion or a physical hinge already divides the usable width.
export function useWideTask(divided = false) {
	const size = useWindow();
	return !divided && !size.separated && size.width >= Math.max(640, 580 * size.scale);
}
