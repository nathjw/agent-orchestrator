import { Fragment, useLayoutEffect, useMemo, useRef, useState, type ReactNode, type RefObject } from "react";
import { createPortal } from "react-dom";
import { ArrowLeft, ChevronRight, FileQuestion, Folder } from "lucide-react";
import { MoreHorizontalIcon, XIcon } from "../../packages/product-ui/src/icons";
import { Download, type DownloadSource } from "./Download";
import { FileIcon } from "./ActionRow";
import type { Archive, ArchiveEntry } from "./client";
import { MarkdownReader, type ReadingText } from "./MarkdownReader";
import { Sheet } from "./Surface";
import { ReadingPane, useView, type Scope } from "./Workspace";

const unavailable: Partial<Record<ArchiveEntry["kind"], string>> = {
	unsupported: "Preview isn’t available for this file type. You can still open the other files.",
	encrypted: "This file is encrypted. You can still open the other files.",
	html: "HTML previews require a separately registered report. HTML inside a ZIP can’t be opened here.",
	nested: "Archives inside a ZIP can’t be opened here.",
	limit: "This file exceeds the size or compression limit. You can still open the other files.",
};

type Position = { source: Archive; trail: ArchiveEntry[]; focus?: string; reading?: boolean };
export function useArchive(source: Archive | undefined, scope: Scope, name: string, key: string) {
	const [position, move] = useState<Position>();
	// Only folder names survive the picker. Entry IDs belong to one listing,
	// even when the host returns the exact same pinned archive.
	const folder = useRef<{ key: string; path: string[] }>(undefined);
	useLayoutEffect(() => {
		if (!source) return move(undefined);
		const trail: ArchiveEntry[] = [];
		if (folder.current?.key === key) {
			for (const part of folder.current.path) {
				const next = source.entries.find(entry => entry.kind === "folder" &&
					(entry.parent ?? undefined) === trail.at(-1)?.id && entry.name === part);
				if (!next) break;
				trail.push(next);
			}
		}
		move({ source, trail });
	}, [source, key]);
	useLayoutEffect(() => {
		if (source && position?.source === source)
			folder.current = { key, path: position.trail.filter(entry => entry.kind === "folder").map(entry => entry.name) };
	}, [position, source, key]);
	if (!source) return;
	const { trail, focus, reading } = position?.source === source ? position : { trail: [] };
	const last = trail.at(-1);
	const member = last?.kind !== "folder" ? last : undefined;
	const path = trail.map(entry => entry.name);
	const archiveName = name.split("/").pop() || name;
	return {
		source, member, focus, reading, archiveName, path, title: last?.name ?? archiveName,
		folder: member ? member.parent : last?.id,
		scope: { ...scope, form: member ? "files/archive-member" : "files/archive-list",
			instance: JSON.stringify([scope.instance, path]), version: scope.version ?? "local" },
		back: last && (() => move({ source, trail: trail.slice(0, -1), focus: last.id })),
		toggleReading: () => move({ source, trail, reading: !reading }),
		open: (entry: ArchiveEntry) => move({ source, trail: [...trail, entry] }),
	};
}

type Navigation = NonNullable<ReturnType<typeof useArchive>>;
const pageSize = 100;
const sortOrder = (entry: ArchiveEntry) => entry.kind === "folder" ? 0 : entry.kind === "markdown" ? 1 : unavailable[entry.kind] ? 3 : 2;
const byName = new Intl.Collator("en", { numeric: true, sensitivity: "base" });
function count(n: number, files = false) {
	return n + (files ? n === 1 ? " file" : " files" : n === 1 ? " entry" : " entries");
}

function size(bytes: number) {
	if (bytes < 1024) return bytes + " B";
	if (bytes < 1048576) return Math.round(bytes / 1024) + " KiB";
	return (bytes / 1048576).toFixed(1) + " MiB";
}

function ArchiveList({ nav }: { nav: Navigation }) {
	const { source, scope, path, folder, focus, archiveName } = nav;
	const [notice, explain] = useState<ArchiveEntry>();
	const entries = useMemo(() => {
		const counts = new Map<string, number>();
		const mixed = new Set<string>();
		const rows = source.entries.filter(entry => {
			if (entry.parent && entry.kind === "folder") mixed.add(entry.parent);
			if (entry.parent) counts.set(entry.parent, (counts.get(entry.parent) ?? 0) + 1);
			return (entry.parent ?? undefined) === folder;
		});
		rows.sort((a, b) => sortOrder(a) - sortOrder(b) || byName.compare(a.name, b.name) || (a.name < b.name ? -1 : 1));
		return { rows, counts, mixed };
	}, [source, folder]);
	const { rows, counts, mixed } = entries;
	const [index, turn] = useView(scope, "index", 0);
	const start = index * pageSize;
	const visible = rows.slice(start, start + pageSize);
	const below = notice === visible.at(-1);
	const list = useRef<HTMLDivElement>(null);
	const message = useRef<HTMLParagraphElement>(null);
	useLayoutEffect(() => {
		if (notice) message.current?.scrollIntoView?.({ block: "nearest" });
	}, [notice]);
	useLayoutEffect(() => {
		const row = list.current?.querySelector<HTMLElement>("[data-return]");
		if (row) row.focus({ preventScroll: true });
	}, [focus]);
	function page(next: number) {
		explain(undefined);
		turn(next);
		list.current?.closest<HTMLElement>(".reading")?.focus({ preventScroll: true });
	}
	return <ReadingPane scope={{ ...scope, version: scope.version + "/" + index }} label="Archive contents" ordered>
		<small className="archive-location" dir={folder ? "rtl" : undefined}>{folder ? <bdi>{[archiveName, ...path].join(" / ")}</bdi> :
			count(rows.length, rows.every(row => row.kind !== "folder"))}</small>
		<div ref={list} className="action-list">
			{visible.map(entry => {
				const { kind, id, name, bytes } = entry;
				const reason = unavailable[kind];
				const detail = reason ? "No preview" : kind === "folder" ? count(counts.get(id) ?? 0, !mixed.has(id)) : size(bytes);
				return <Fragment key={id}>
					<button type="button" className="action-row" data-anchor={name} data-destination={id}
						data-return={id === focus || undefined} aria-label={name + (kind === "folder" ? " folder" : "") + " · " + detail}
						onClick={() => reason ? explain(entry) : nav.open(entry)}>
						{reason ? <FileQuestion aria-hidden /> : kind === "folder" ? <Folder aria-hidden /> : <FileIcon path={name} />}
						<span><bdi title={name}>{name}</bdi></span><small>{detail}</small>{!reason && <ChevronRight aria-hidden />}
					</button>
					{notice === entry && !below && <p ref={message} role="status">{reason}</p>}
				</Fragment>;
			})}
		</div>
		{!rows.length && <p>{folder ? "Empty folder" : "Empty archive"}</p>}
		{notice && below && <p ref={message} role="status">{unavailable[notice.kind]}</p>}
		{rows.length > pageSize && <div className="reader-tools">
			<button className="ghost" disabled={!index} onClick={() => page(index - 1)}>Previous</button>
			<small>{start + 1}–{Math.min(start + pageSize, rows.length)} of {rows.length}</small>
			<button className="ghost" disabled={start + pageSize >= rows.length} onClick={() => page(index + 1)}>Next</button>
		</div>}
	</ReadingPane>;
}

export function ArchiveReader({ download, nav, pane, inline, markdownRef, subtitle, close, tools, showDialogs = true, toggle, details, warnings, expand, children, viewer, text, returnAnchor }: {
	download?: DownloadSource; nav: Navigation; subtitle?: string; pane?: HTMLElement | null; inline?: boolean; markdownRef?: RefObject<HTMLDivElement | null>; close: () => void;
	tools: boolean; showDialogs?: boolean; toggle: (value: boolean) => void; details: ReactNode; warnings?: ReactNode; expand?: ReactNode;
	children: ReactNode; viewer?: ReactNode; text?: ReadingText; returnAnchor?: string;
}) {
	const { back, title, member, path, archiveName, scope } = nav;
	const frame = useRef<HTMLDivElement>(null);
	const bar = useRef<HTMLDivElement>(null);
	const markdown = member?.kind === "markdown";
	const previous = back && <button className="ghost" aria-label={"Back to " + (path.at(-2) ?? archiveName)}
		onClick={back}><ArrowLeft /></button>;
	useLayoutEffect(() => {
		if (!nav.focus && !tools) queueMicrotask(() => frame.current?.querySelector("h2")?.focus({ preventScroll: true }));
	}, [member, nav.folder, pane]);
	const info = <><bdi>{[archiveName, ...path].join(" / ")}</bdi>{details}</>;
	const reader = <div ref={frame} className="archive-reader">
		{markdown ? <MarkdownReader inline ref={markdownRef} expandable={!!(pane || inline)} back={previous}
			scope={scope} name={title} content={text} close={close} details={info}>
			{warnings}{children}
		</MarkdownReader> : <div className="beside-reader">
			<div ref={bar} className="bar file-heading">
				{previous}
				<h2 tabIndex={-1} title={title}><bdi>{title}</bdi>{!back && subtitle && <small>{subtitle}</small>}</h2>
				{expand}
				<button className="ghost" aria-label="File actions" aria-haspopup="dialog" aria-expanded={tools && showDialogs}
					data-restore-focus={tools ? "" : undefined}
					onClick={() => toggle(true)}><MoreHorizontalIcon /></button>
				<button className="ghost" aria-label={"Close " + archiveName} onClick={close}><XIcon /></button>
			</div>
			<div className="reader">
				{warnings}
				{member ? children : <ArchiveList key={nav.folder ?? ""} nav={nav} />}
			</div>
			{tools && showDialogs && <Sheet panel="files" title="File actions" anchorBar={bar} close={() => toggle(false)}>
				<div className="panel-list" onClick={e => { if ((e.target as Element).closest("button")) toggle(false); }}>
					{!member && download && <Download source={download} display="row" />}
					{member?.kind === "text" && <button className="ghost" onClick={nav.toggleReading}>
						{nav.reading ? "Hide reading controls" : "Reading controls"}</button>}
					{info}
					<button className="ghost" onClick={() => toggle(false)}>Done</button>
				</div>
			</Sheet>}
		</div>}
	</div>;
	return <>
		{pane ? createPortal(reader, pane) : inline ? reader :
			<Sheet title={title} panel="markdown" returnAnchor={returnAnchor} close={back ?? close}>{reader}</Sheet>}
		{viewer}
	</>;
}
