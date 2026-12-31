import { Fragment, useLayoutEffect, useMemo, useRef, useState, type ReactNode, type RefObject } from "react";
import { createPortal } from "react-dom";
import { ArrowLeft, ChevronRight, FileQuestion, Folder } from "lucide-react";
import { XIcon } from "../../packages/product-ui/src/icons";
import { Download, type Original, type DownloadSource } from "./Download";
import { FileIcon } from "./ActionRow";
import type { Archive, ArchiveEntry } from "./client";
import { MarkdownReader, type ReadingText } from "./MarkdownReader";
import { FileMenu, type FileOptions, type useFileMenu } from "./FileMenu";
import { Sheet, sheetPortal } from "./Surface";
import { ReadingPane, useView, type Scope } from "./Workspace";

const unavailable: Partial<Record<ArchiveEntry["kind"], string>> = {
	unsupported: "Preview isn’t available for this file type. You can still open the other files.",
	encrypted: "This file is encrypted. You can still open the other files.",
	html: "HTML previews require a separately registered report. HTML inside a ZIP can’t be opened here.",
	nested: "Archives inside a ZIP can’t be opened here.",
	limit: "This file exceeds the size or compression limit. You can still open the other files.",
};

type Position = { source: Archive; trail: ArchiveEntry[]; focus?: string; reading?: boolean; notice?: ArchiveEntry };
export function useArchive(source: Archive | undefined, scope: Scope, name: string, key: string) {
	const [damaged, mark] = useState<{ key: string; indexes: number[] }>();
	const [position, move] = useState<Position>();
	// Rebind UI position only within the same immutable pin. The fresh
	// listing owns every token used for preview and save.
	const previous = useRef<{ key: string; position: Position }>(undefined);
	useLayoutEffect(() => {
		if (!source) return move(undefined);
		const saved = previous.current?.key === key ? previous.current.position : undefined;
		const restore = (entry: ArchiveEntry) => {
			if (!saved) return;
			const next = source.entries[saved.source.entries.indexOf(entry)];
			return next?.name === entry.name && next.kind === entry.kind ? next : undefined;
		};
		const trail: ArchiveEntry[] = [];
		for (const entry of saved?.trail ?? []) {
			const next = restore(entry);
			if (!next || (next.parent ?? undefined) !== trail.at(-1)?.id) break;
			trail.push(next);
		}
		move({ source, trail, reading: saved?.reading, notice: saved?.notice && restore(saved.notice) });
	}, [source, key]);
	useLayoutEffect(() => {
		if (position && position.source === source) previous.current = { key, position };
	}, [position, source, key]);
	if (!source) return;
	const { trail, focus, reading, notice } = position?.source === source ? position : { trail: [] };
	const last = trail.at(-1);
	const member = last?.kind !== "folder" ? last : undefined;
	const path = trail.map(entry => entry.name);
	const archiveName = name.split("/").pop() || name;
	return {
		source, member, focus, reading, notice, archiveName, path, title: last?.name ?? archiveName,
		explain: (notice?: ArchiveEntry) => move({ source, trail, notice }),
		damaged: damaged?.key === key && notice && damaged.indexes.includes(source.entries.indexOf(notice)),
		markDamaged: () => notice && mark(old => ({ key, indexes: [
			...(old?.key === key ? old.indexes : []), source.entries.indexOf(notice),
		] })),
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

function selection(nav: Navigation, original?: Original, entry?: ArchiveEntry): DownloadSource | undefined {
	if (!original || entry && (!entry.exportable || ["folder", "encrypted", "limit"].includes(entry.kind))) return;
	return { kind: "archive", handle: original.handle, original, archive: nav.source.archive, entry: entry?.id,
		name: entry?.name ?? nav.archiveName, bytes: entry?.bytes ?? (original.kind === "artifact" ? original.size : original.bytes) };
}

function ArchiveList({ nav, download }: { nav: Navigation; download?: Original }) {
	const { source, scope, path, folder, focus, archiveName, notice, explain } = nav;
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
	const message = useRef<HTMLDivElement>(null);
	const save = notice && !nav.damaged && selection(nav, download, notice);
	const explanation = notice && <div ref={message} className="archive-notice">
		{nav.damaged ? <p role="alert">This file is damaged. You can still open the other files.</p> :
			<p role="status">{save && notice.kind === "unsupported" ? "No preview for this file type." : unavailable[notice.kind]}</p>}
		{save && <Download source={save} display="fallback" damaged={nav.markDamaged} />}
	</div>;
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
					{notice === entry && !below && explanation}
				</Fragment>;
			})}
		</div>
		{!rows.length && <p>{folder ? "Empty folder" : "Empty archive"}</p>}
		{below && explanation}
		{rows.length > pageSize && <div className="reader-tools">
			<button className="ghost" disabled={!index} onClick={() => page(index - 1)}>Previous</button>
			<small>{start + 1}–{Math.min(start + pageSize, rows.length)} of {rows.length}</small>
			<button className="ghost" disabled={start + pageSize >= rows.length} onClick={() => page(index + 1)}>Next</button>
		</div>}
	</ReadingPane>;
}

export function ArchiveReader({ download, nav, pane, inline, markdownRef, subtitle, close, controls, showDialogs = true,
	imageAnchor, versions, action, details, memberReady, warnings, expand, children, viewer, text, returnAnchor }: {
	download?: Original; nav: Navigation; subtitle?: string; pane?: HTMLElement | null; inline?: boolean; markdownRef?: RefObject<HTMLDivElement | null>; close: () => void;
	controls: ReturnType<typeof useFileMenu>; showDialogs?: boolean; imageAnchor?: RefObject<HTMLButtonElement | null>;
	versions?: FileOptions["versions"]; action?: ReactNode; memberReady: boolean; details: ReactNode; warnings?: ReactNode; expand?: ReactNode;
	children: ReactNode; viewer?: ReactNode; text?: ReadingText; returnAnchor?: string;
}) {
	const { back, title, member, path, archiveName, scope } = nav;
	const frame = useRef<HTMLDivElement>(null);
	const save = !member || memberReady ? selection(nav, download, member) : undefined;
	const markdown = member?.kind === "markdown";
	const previous = back && <button className="ghost" aria-label={"Back to " + (path.at(-2) ?? archiveName)}
		onClick={back}><ArrowLeft /></button>;
	useLayoutEffect(() => {
		if (!nav.focus && !controls.menu) queueMicrotask(() => frame.current?.querySelector("h2")?.focus({ preventScroll: true }));
	}, [member, nav.folder, pane]);
	const info = <><bdi>{[archiveName, ...path].join(" / ")}</bdi>{details}</>;
	const menu = showDialogs && !markdown && <FileMenu controls={controls} scope={scope} details={info} download={save}
		imageAnchor={viewer ? imageAnchor : undefined} action={action} versions={versions}
		archive={{ reading: nav.reading, toggleReading: member?.kind === "text" ? nav.toggleReading : undefined }} />;
	const reader = <div ref={frame} className="archive-reader">
		{markdown ? <MarkdownReader inline ref={markdownRef} expandable={!!(pane || inline)} back={previous}
			scope={scope} name={title} download={save} content={text} close={close} details={info}>
			{warnings}{children}
		</MarkdownReader> : <div className="beside-reader">
			<div ref={controls.bar} className="bar file-heading">
				{previous}
				<h2 tabIndex={-1} title={title}><bdi>{title}</bdi>{!back && subtitle && <small>{subtitle}</small>}</h2>
				{expand}
				{controls.button}
				<button className="ghost" aria-label={"Close " + archiveName} onClick={close}><XIcon /></button>
			</div>
			<div className="reader">
				{warnings}
				{member ? children : <ArchiveList key={nav.folder ?? ""} nav={nav} download={download} />}
			</div>
			{!viewer && menu}
		</div>}
	</div>;
	return <>
		{pane ? createPortal(reader, pane) : inline ? reader :
			<Sheet title={title} panel="markdown" returnAnchor={returnAnchor} close={back ?? close}>{reader}</Sheet>}
		{viewer}
		{viewer && sheetPortal(menu)}
	</>;
}
