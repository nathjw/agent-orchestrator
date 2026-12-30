import { Check } from "lucide-react";
import { memo, useLayoutEffect, useRef, useState } from "react";
import { HostError } from "./client";
import { FileMarkdown, Markdown } from "./Markdown";
import type { Section, TextWindows } from "./textWindows";

type Format = { source?: boolean; open?: (href: string) => void; anchor?: string };

const Block = memo(function Block({ section, source, open, anchor }: Format & { section: Section }) {
	const { index, prefix, text, literal } = section;
	const id = (anchor ?? "text") + "-" + index;
	if (source || literal) {
		// Inline anchors keep long lines continuous and selectable while
		// limiting the reflow distance when the phone folds.
		const runs = [];
		for (let start = 0; start < text.length;) {
			let end = Math.min(start + 256, text.length);
			if (end < text.length && /[\ud800-\udbff\r]/.test(text[end - 1])) end--;
			runs.push(<span key={start} data-anchor={id + "-" + start}>{text.slice(start, end)}</span>);
			start = end;
		}
		return prefix && !source ? <pre tabIndex={0}><code>{runs}</code></pre> : <span className="text-run">{runs}</span>;
	}
	if (open) return <div data-anchor={id}><Markdown columns={section.columns} text={prefix + text} open={open} /></div>;
	return <FileMarkdown columns={section.columns} text={prefix + text} anchor={id} />;
});

export function TextSections({ windows, ending, initial, ...format }: Format & { windows: TextWindows; ending?: string; initial?: number }) {
	const [{ busy, failure }, setStatus] = useState<{
		busy?: boolean; failure?: { previous: boolean; stale: boolean };
	}>({});
	const [resume, setResume] = useState(() => initial !== undefined && !windows.sections.some(s => s.index === initial) ? initial : undefined);
	const backwards = useRef(false);
	const active = useRef<AbortController | null>(null);
	const bottom = useRef<HTMLButtonElement>(null);
	const sections = windows.sections;
	const more = !sections.length || !!sections.at(-1)?.next;

	async function load(previous: boolean, canCommit?: () => boolean) {
		if (active.current || windows.sections !== sections || (previous ? !sections[0]?.index : resume === undefined && !more)) return;
		const controller = new AbortController();
		active.current = controller;
		setStatus({ busy: true });
		try {
			backwards.current = previous;
			if (resume !== undefined) {
				await windows.restore(resume, controller.signal);
				if (!controller.signal.aborted) setResume(undefined);
			} else await windows.move(previous, controller.signal, canCommit);
			if (!controller.signal.aborted) setStatus({});
		} catch (error) {
			if (!controller.signal.aborted) setStatus({ failure: { previous, stale: error instanceof HostError &&
				(error.failure === "STALE" || error.failure === "DENIED" || [403, 404, 409].includes(error.status)) } });
		} finally {
			if (active.current === controller) active.current = null;
		}
	}
	useLayoutEffect(() => {
		if (!sections.length || resume !== undefined) void load(false);
		else setStatus({});
		return () => { active.current?.abort(); active.current = null; };
	}, [windows]);
	useLayoutEffect(() => {
		const button = bottom.current;
		if (busy || failure || !button || typeof IntersectionObserver === "undefined") return;
		const root = button.closest(".reading");
		const article = button.closest("article");
		if (!article) return;
		// A few very long code lines can fit vertically in one viewport.
		// Watch the last anchor we'd evict as well as the prefetch button.
		const full = windows.full;
		const id = (format.anchor ?? "text") + "-" + sections[0]?.index;
		const last = full && Array.from(article.querySelectorAll<HTMLElement>("[data-anchor]")).findLast(node =>
			node.dataset.anchor === id || node.dataset.anchor?.startsWith(id + "-"));
		const safe = () => bottom.current === button && !backwards.current && window.getSelection()?.isCollapsed !== false &&
			(!full || !!last && last.getBoundingClientRect().bottom <= (root?.getBoundingClientRect().top ?? 0));
		let near = false;
		const observer = new IntersectionObserver(entries => {
			for (const entry of entries) if (entry.target === button) {
				near = entry.isIntersecting;
				if (!near) backwards.current = false;
			}
			if (near && safe()) void load(false, safe);
		}, { root, rootMargin: "0px 0px 480px" });
		observer.observe(button);
		if (last) observer.observe(last);
		return () => observer.disconnect();
	}, [sections, busy, failure]);

	function control(previous: boolean) {
		const problem = failure?.previous === previous;
		return <>
			{problem && <small role="alert" className="partial">{failure.stale ?
				"Partial preview · Source changed, expired or invalid. Close and reopen to check it again." :
				"Partial preview · Couldn’t load this section."}</small>}
			{!(problem && failure.stale) && <button className="ghost text-load" disabled={busy}
				ref={previous ? undefined : bottom} onClick={() => void load(previous)}>
				{problem ? "Retry section" : previous ? "Load previous section" : "Load more"}
			</button>}
		</>;
	}
	if (resume !== undefined) return failure ? control(false) : <small role="status">Restoring reading position…</small>;
	return <>
		{!!sections[0]?.index && control(true)}
		{sections.map(section => <Block key={section.index} section={section} {...format} />)}
		{more ? control(false) : ending && <small className="text-end" role="status"><Check aria-hidden />{ending}</small>}
	</>;
}
