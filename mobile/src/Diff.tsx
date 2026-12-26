import { useEffect, useMemo, useRef, useState } from "react";
import { MessageSquareIcon } from "../../packages/product-ui/src/icons";
import { diffPage, lineText, quoteDiff, short, type FileDetail, type Revision, type Selection, type Source } from "./changeModel";
import type { PairedClient, Session } from "./client";
import { acceptsMessages, canReply, checkDestination, identity } from "./conversation";
import { instance, taskRoute } from "./discovery";
import type { Navigation } from "./Shell";
import { ReadingPane, useAppendDraft, useView, type Scope } from "./Workspace";

export function Pages({ page, pages, select }: { page: number; pages: number; select: (page: number) => void }) {
	if (pages < 2) return null;
	return <div className="change-tools">
		<button className="ghost" disabled={!page} onClick={() => select(page - 1)}>Previous</button>
		<label>Page <input aria-label="Page number" type="number" min="1" max={pages} key={page} defaultValue={page + 1}
			onKeyDown={e => { if (e.key === "Enter") e.currentTarget.blur(); }}
			onBlur={e => {
				const n = e.target.valueAsNumber;
				if (Number.isInteger(n) && n > 0 && n <= pages) select(n - 1);
				else e.target.value = String(page + 1);
			}} /> of {pages}</label>
		<button className="ghost" disabled={page + 1 >= pages} onClick={() => select(page + 1)}>Next</button>
	</div>;
}

function selection(node: HTMLElement | null): Selection | undefined {
	const picked = window.getSelection();
	if (!picked?.rangeCount || picked.isCollapsed || !node) return;
	const range = picked.getRangeAt(0);
	if (!node.contains(range.commonAncestorContainer)) return;
	// Read offsets in the code spans only. Gutters and accessibility labels
	// must never become part of the excerpt.
	const cells = [...node.querySelectorAll<HTMLElement>("[data-line]")].filter(cell => range.intersectsNode(cell));
	const first = cells[0], last = cells.at(-1);
	if (!first || !last) return;
	return { first: Number(first.dataset.line), last: Number(last.dataset.line),
		start: first.firstChild === range.startContainer ? range.startOffset : 0,
		end: last.firstChild === range.endContainer ? range.endOffset : last.textContent!.length };
}

export function Diff({ file, source, revision, scope, client, lead, nav, full, notice }: {
	file: FileDetail; source: Source; revision: Revision; scope: Scope; client?: PairedClient; lead: Session;
	nav: Navigation; full: boolean; notice?: string;
}) {
	const [page, select] = useView(scope, "diff-page", 0);
	const { rows, pages, clipped } = useMemo(() => diffPage(file.diff, page), [file.diff, page]);
	const anchor = { ...scope, form: "diff/" + page };
	const [picked, remember] = useView<Selection | undefined>(anchor, "selection", undefined);
	const code = useRef<HTMLDivElement>(null);
	const active = useRef<AbortController | null>(null);
	const append = useAppendDraft();
	const [error, report] = useState("");
	const [busy, wait] = useState(false);
	useEffect(() => () => active.current?.abort(), []);
	useEffect(() => {
		function capture() {
			const next = selection(code.current);
			if (next && (next.first !== picked?.first || next.last !== picked.last || next.start !== picked.start || next.end !== picked.end)) remember(next);
		}
		document.addEventListener("selectionchange", capture);
		return () => document.removeEventListener("selectionchange", capture);
	}, [rows, picked]);
	async function quote() {
		if (!client || active.current || !rows.length) return;
		const range = selection(code.current) ?? picked ?? { first: 0, last: rows.length - 1, start: 0, end: lineText(rows.at(-1)!).length };
		const text = quoteDiff(rows, range, file, source, revision);
		if (new TextEncoder().encode(text).length > 24576) return report("Select a shorter quote (24 KiB maximum).");
		const controller = new AbortController();
		active.current = controller;
		wait(true);
		try {
			const project = lead.projectId ?? "";
			const chat = await checkDestination(client, { kind: "chat", draft: "reply", version: "1",
				project, owner: lead.id, instance: instance(lead) }, controller.signal, undefined, lead);
			if (!acceptsMessages(chat)) throw new Error();
			if (controller.signal.aborted || client.signal.aborted) return;
			append({ project, instance: instance(lead), agent: lead.id, form: "chat/reply", version: identity(chat) }, text);
			nav.open(taskRoute(lead, { tab: "Chat" }));
		} catch { report("Can’t verify the lead conversation. Refresh before drafting."); }
		finally { active.current = null; wait(false); }
	}
	const binary = file.binary || /^(?:Binary files .* differ|GIT binary patch)/m.test(file.diff);
	return <>
		{full && <small>{source.url ? "PR #" + source.number : "Workspace"} · {short(revision.head || file.fileFingerprint)} {notice}</small>}
		{file.diffTruncated && <p className="partial">Diff truncated by host. Inspect the rest on Desktop.</p>}
		{clipped && <small className="partial">Long lines shortened to 4,096 characters. Quotes include visible text only.</small>}
		{file.contentTruncated && <small>Full file content truncated</small>}
		{binary ? <p>{file.imageMediaType || /\.(png|gif|jpe?g|webp|avif|bmp)$/i.test(file.path) ? "Binary image" : "Binary file"} · {file.size} bytes · Preview on Desktop</p> :
			!rows.length ? <p>{file.status === "renamed" ? "Rename without text changes." : "No text hunks available."}</p> : <>
				<Pages page={page} pages={pages} select={select} />
				<ReadingPane label="Unified diff" scope={anchor}>
					<div className="patch" ref={code}>{rows.map((row, i) => {
						const selected = picked && i >= picked.first && i <= picked.last;
						return <div key={i} className={row.kind + (selected ? " picked" : "")} data-anchor={String(i)}>
							{row.kind !== "hunk" && <span className="gutter" role="img" aria-label={
								[row.oldNo && "Old line " + row.oldNo, row.newNo && "New line " + row.newNo].filter(Boolean).join(", ")}>
								{row.kind === "del" ? "−" : row.kind === "add" ? "+" : " "}{row.newNo ?? row.oldNo}</span>}
							<span data-line={i}>{lineText(row)}</span>
						</div>;
					})}</div>
				</ReadingPane>
				{error && <p role="alert">{error}</p>}
				{canReply(lead) ? <div className="change-tools">
					{picked && <button className="ghost" onClick={() => { window.getSelection()?.removeAllRanges(); remember(undefined); }}>Clear selection</button>}
					<button className="secondary" disabled={busy || !client} onPointerDown={e => e.preventDefault()} onClick={quote}>
						<MessageSquareIcon />{picked ? "Quote selection in Chat" : pages > 1 ? "Quote page in Chat" : "Quote diff in Chat"}</button>
				</div> : <small>Lead Chat unavailable. Use Desktop for feedback.</small>}
			</>}
	</>;
}
