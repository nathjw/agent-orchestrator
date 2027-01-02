import { ChevronLeft, ChevronRight, Download as DownloadIcon } from "lucide-react";
import { Downloads } from "./Download";
import { Sheet } from "./Surface";
import { useContext, useEffect, useMemo, useRef, useState } from "react";
import { MessageSquareIcon } from "../../packages/product-ui/src/icons";
import { type ChangeSource, short, diffPage, lineText, quoteDiff, type FileDetail, type Revision, type Selection, type Source } from "./changeModel";
import type { PairedClient, Session } from "./client";
import { acceptsMessages, canReply, checkDestination, identity } from "./conversation";
import { instance, taskRoute } from "./discovery";
import type { Navigation } from "./Shell";
import { ReadingPane, useAppendDraft, useView, type Scope } from "./Workspace";

export function Pages({ page, pages, select, noun }: { page: number; pages: number; select: (page: number) => void; noun?: string }) {
	if (pages < 2) return null;
	return <div className="change-tools">
		<button className="ghost" aria-label={noun && "Previous " + noun} disabled={!page} onClick={() => select(page - 1)}>{noun ? <ChevronLeft /> : "Previous"}</button>
		<label>{!noun && "Page "}<input aria-label={noun ? "Page of " + noun : "Page number"} type="number" min="1" max={pages} key={page} defaultValue={page + 1}
			onKeyDown={e => { if (e.key === "Enter") e.currentTarget.blur(); }}
			onBlur={e => {
				const n = e.target.valueAsNumber;
				if (Number.isInteger(n) && n > 0 && n <= pages) select(n - 1);
				else e.target.value = String(page + 1);
			}} /> of {pages}</label>
		<button className="ghost" aria-label={noun && "Next " + noun} disabled={page + 1 >= pages} onClick={() => select(page + 1)}>{noun ? <ChevronRight /> : "Next"}</button>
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

function description(side: ChangeSource) {
	return side.side === "before" ? "Download base version" : "prNumber" in side ? "Download PR version" : "Download working file";
}

function DownloadChange({ downloads, refresh }: { downloads: ChangeSource[]; refresh: () => void }) {
	const start = useContext(Downloads);
	const [choices, choose] = useState<ChangeSource[]>([]);
	const first = downloads[0];
	if (!first) return null;
	const title = first.path.split("/").at(-1)!;
	const label = downloads.length > 1 ? "Download" : description(first);
	return <>
		<button className="ghost download-change" disabled={!start} aria-label={label + " · " + title}
			aria-haspopup={downloads.length > 1 ? "dialog" : undefined} onPointerDown={e => e.preventDefault()}
			onClick={() => downloads.length > 1 ? choose(downloads) : start?.(first, refresh)}>
			<DownloadIcon aria-hidden /></button>
		{choices.length > 0 && <Sheet small title={title} subtitle={"prNumber" in first ? "PR #" + first.prNumber : "Workspace"}
			close={() => choose([])}>
			{choices.map(item => <button className="ghost change-version" key={item.side} disabled={!start}
				onClick={() => { choose([]); start?.(item, refresh); }}>
				<DownloadIcon aria-hidden /><span>{description(item)}
					<small>{item.side === "after" ? "After changes" + ("prNumber" in item ? " · " + short(item.expectedTipSha) : "") :
						"Before changes · " + short(item.expectedBaseSha)}
						{item.originalPath !== item.path && <> · <bdi>{item.originalPath.split("/").at(-1)}</bdi></>}</small>
				</span>
			</button>)}
		</Sheet>}
	</>;
}

export function Diff({ file, source, revision, scope, client, lead, nav, downloads, refresh, wrap, navigation }: {
	wrap?: boolean; navigation?: React.ReactNode;
	file: FileDetail; source: Source; revision: Revision; scope: Scope; client?: PairedClient; lead: Session;
	nav: Navigation; downloads: ChangeSource[]; refresh: () => void;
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
			const visible = append({ project, instance: instance(lead), agent: lead.id, form: "chat/reply", version: identity(chat) }, text);
			if (!visible) nav.open(taskRoute(lead, { tab: "Chat" }));
		} catch { report("Can’t verify the lead conversation. Refresh before drafting."); }
		finally { active.current = null; wait(false); }
	}
	const download = downloads.length > 0 && <DownloadChange key={file.fileFingerprint} downloads={downloads} refresh={refresh} />;
	const actions = <div className="change-tools diff-actions">
		{navigation}
		{picked && <button className="ghost" onClick={() => { window.getSelection()?.removeAllRanges(); remember(undefined); }}>Clear selection</button>}
		{canReply(lead) ? <button className="ghost quote-diff" disabled={busy || !client} onPointerDown={e => e.preventDefault()} onClick={quote}>
			<MessageSquareIcon />{picked ? "Quote selection in Chat" : pages > 1 ? "Quote page in Chat" : "Quote diff in Chat"}</button> :
			<small>Lead Chat unavailable. Use Desktop for feedback.</small>}
		{download}
	</div>;
	const binary = file.binary || /^(?:Binary files .* differ|GIT binary patch)/m.test(file.diff);
	return <>
		{file.diffTruncated && <p className="partial">Diff truncated by host. Inspect the rest on Desktop.</p>}
		{clipped && <small className="partial">Long lines shortened to 4,096 characters. Quotes include visible text only.</small>}
		{file.contentTruncated && <small>Full file content truncated</small>}
		{binary ? <p>{file.imageMediaType || /\.(png|gif|jpe?g|webp|avif|bmp)$/i.test(file.path) ? "Binary image" : "Binary file"} · {file.size} bytes · Preview on Desktop</p> :
			!rows.length ? <p>{file.status === "renamed" ? "Rename without text changes." : "No text hunks available."}</p> : <>
				<Pages page={page} pages={pages} select={select} />
				<ReadingPane label="Unified diff" scope={anchor} ordered>
					<div className={"patch" + (wrap ? " wrapped" : "")} ref={code}>{rows.map((row, i) => {
						const selected = picked && i >= picked.first && i <= picked.last;
						return <div key={i} className={row.kind + (selected ? " picked" : "")} data-anchor={String(i)}>
							{row.kind !== "hunk" && <span className="gutter" role="img" aria-label={
								[row.oldNo && "Old line " + row.oldNo, row.newNo && "New line " + row.newNo].filter(Boolean).join(", ")}>
								{row.kind === "del" ? "−" : row.kind === "add" ? "+" : " "}{row.newNo ?? row.oldNo}</span>}
							<span data-line={i}>{lineText(row)}</span>
						</div>;
					})}</div>
					<small>{file.path} · {short(revision.head || file.fileFingerprint)}</small>
				</ReadingPane>
				{error && <p role="alert">{error}</p>}
				{actions}
			</>}
		{(binary || !rows.length) && <div className="change-tools diff-actions">{navigation}{download}</div>}
	</>;
}
