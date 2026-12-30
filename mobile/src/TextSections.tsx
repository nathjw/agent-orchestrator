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

export function TextSections({ windows, ending, ...format }: Format & { windows: TextWindows; ending?: string }) {
	const [{ busy, failure }, setStatus] = useState<{
		busy?: boolean; failure?: { previous: boolean; stale: boolean };
	}>({});
	const active = useRef<AbortController | null>(null);
	const bottom = useRef<HTMLButtonElement>(null);
	const sections = windows.sections;
	const more = !sections.length || !!sections.at(-1)?.next;

	async function load(previous: boolean) {
		if (active.current || windows.sections !== sections || (previous ? !sections[0]?.index : !more)) return;
		const controller = new AbortController();
		active.current = controller;
		setStatus({ busy: true });
		try {
			await windows.move(previous, controller.signal);
			if (!controller.signal.aborted) setStatus({});
		} catch (error) {
			if (!controller.signal.aborted) setStatus({ failure: { previous, stale: error instanceof HostError &&
				(error.failure === "STALE" || error.failure === "DENIED" || [403, 404, 409].includes(error.status)) } });
		} finally {
			if (active.current === controller) active.current = null;
		}
	}
	useLayoutEffect(() => {
		if (!sections.length) void load(false);
		else setStatus({});
		return () => { active.current?.abort(); active.current = null; };
	}, [windows]);
	useLayoutEffect(() => {
		const button = bottom.current;
		if (busy || failure || !button || typeof IntersectionObserver === "undefined") return;
		const observer = new IntersectionObserver(entries => {
			if (bottom.current === button && entries.some(entry => entry.isIntersecting) && window.getSelection()?.isCollapsed !== false)
				void load(false);
		}, { root: button.closest(".reading"), rootMargin: "0px 0px 480px" });
		observer.observe(button);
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
	return <>
		{!!sections[0]?.index && control(true)}
		{sections.map(section => <Block key={section.index} section={section} {...format} />)}
		{more ? control(false) : ending && <small className="text-end" role="status"><Check aria-hidden />{ending}</small>}
	</>;
}
