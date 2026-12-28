import { createContext, useContext, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";

// Retain admitted frames until their presentation unmounts: expansion and scroll
// must not reset interactive state. Further pages stay explicit readable previews.
const leases = new Set<symbol>();
const listeners = new Set<() => void>();
const subscribe = (listener: () => void) => { listeners.add(listener); return () => { listeners.delete(listener); }; };
const notify = () => { for (const listener of listeners) listener(); };
const MAX_HTML_FRAMES = 3;
export const HtmlFrameRetention = createContext<((lease: symbol, retained: boolean) => void) | undefined>(undefined);
export function useHtmlFrameAdmission(foreground = false) {
	const container = useRef<HTMLDialogElement>(null);
	const [near, setNear] = useState(foreground);
	const retain = useContext(HtmlFrameRetention);
	const [lease] = useState(() => Symbol("html-frame"));
	const count = useSyncExternalStore(subscribe, () => leases.size);
	const [admitted, setAdmitted] = useState(false);
	useEffect(() => {
		if (!container.current || typeof IntersectionObserver === "undefined") return;
		const observer = new IntersectionObserver(([entry]) => {
			if (entry?.isIntersecting) { setNear(true); observer.disconnect(); }
		}, { rootMargin: "200px" });
		observer.observe(container.current);
		return () => observer.disconnect();
	}, []);
	useLayoutEffect(() => {
		if (near && !leases.has(lease) && leases.size < MAX_HTML_FRAMES) {
			leases.add(lease); setAdmitted(true); notify();
		}
	}, [near, admitted, count, lease]);
	useEffect(() => () => { if (leases.delete(lease)) notify(); }, [lease]);
	useEffect(() => { if (admitted) retain?.(lease, true); return () => retain?.(lease, false); }, [admitted, lease, retain]);
	return { container, admitted, near, request: () => setNear(true), release: () => { setNear(false); setAdmitted(false); leases.delete(lease); notify(); } };
}
