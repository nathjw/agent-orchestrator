import { useLayoutEffect, useRef } from "react";
import type { Viewports } from "./useWorkflowViewport";
import { Button } from "./ui/button";
import { Code2, RotateCcw } from "./app-icons";

export function WorkflowSource({ views, source, name, readOnly, failure, detail, problem, reset, update }: {
	views: Viewports;
	source: string;
	name: string;
	readOnly: boolean;
	failure: string;
	detail: string;
	problem: number;
	reset?: () => void;
	update: (text: string) => void;
}) {
	const gutter = useRef<HTMLDivElement>(null);
	const field = useRef<HTMLTextAreaElement>(null);
	const lines = source.split("\n");

	function sync() {
		if (gutter.current && field.current) gutter.current.scrollTop = field.current.scrollTop;
	}
	useLayoutEffect(() => {
		const el = field.current!;
		const saved = views.source;
		if (saved) {
			el.setSelectionRange(saved.start, saved.end);
			el.scrollTop = saved.top;
			el.scrollLeft = saved.left;
		}
		return () => {
			views.source = { top: el.scrollTop, left: el.scrollLeft, start: el.selectionStart, end: el.selectionEnd };
		};
	}, [views]);
	useLayoutEffect(sync, [source]);
	function locate() {
		const target = field.current!;
		const offset = lines.slice(0, problem - 1).reduce((n, line) => n + line.length + 1, 0);
		target.focus();
		target.setSelectionRange(offset, offset + lines[problem - 1].length);
		target.scrollTop = Math.max(0, (problem - 3) * parseFloat(getComputedStyle(target).lineHeight));
	}
	return (
		<div className="flex min-h-0 min-w-0 flex-1 flex-col">
			<div className="flex items-center gap-2 border-b border-border px-3 py-2 text-xs">
				<Code2 className="size-4 shrink-0" />
				<span className="mr-auto truncate font-mono" title={name}>{name || "untitled"}.yaml</span>
				{reset && <Button size="sm" variant="quiet" onClick={() => { reset(); field.current?.focus(); }}><RotateCcw />Restore last parse</Button>}
			</div>
			{failure && (
				<div className="flex max-h-28 shrink-0 items-start gap-2 overflow-auto border-b border-border p-2 text-error">
					<div><p role="alert">{failure}</p>{detail && <details><summary>Technical details</summary>{detail}</details>}</div>
					{problem > 0 && problem <= lines.length &&
						<Button size="sm" variant="outline" onClick={locate}>Go to line {problem}</Button>}
				</div>
			)}
			<div className="flex min-h-0 flex-1 bg-muted/30 font-mono text-[13px] leading-[22px]">
				<div aria-hidden="true" ref={gutter} className="shrink-0 overflow-hidden border-r border-border px-3 py-4 text-right whitespace-pre text-muted-foreground select-none">
					{lines.map((_, i) => i + 1).join("\n")}
				</div>
				<textarea ref={field} aria-label="Workflow YAML" spellCheck={false} wrap="off"
					className="min-h-0 min-w-0 flex-1 resize-none overflow-auto bg-transparent px-3 py-4 font-mono [tab-size:2]"
					readOnly={readOnly} value={source} onChange={(event) => update(event.target.value)} onScroll={sync} />
			</div>
			{!readOnly && <p className="border-t border-border px-3 py-2 text-xs text-muted-foreground">
				Visual edits and publishing reformat YAML and remove comments. Draft saves keep your text.
			</p>}
		</div>
	);
}
