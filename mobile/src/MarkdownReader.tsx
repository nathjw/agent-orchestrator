import { useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { createPortal } from "react-dom";
import { ArrowLeft, Check, Copy, FileCode, FileText, History, Info, Minimize2 } from "lucide-react";
import { MoreHorizontalIcon, XIcon } from "../../packages/product-ui/src/icons";
import type { Preview } from "./client";
import { FileMarkdown } from "./Markdown";
import { Sheet } from "./Surface";
import { ReadingPane, useView, type Scope } from "./Workspace";
import { WorkspaceIcon } from "./WorkspaceIcon";

type TextPreview = Extract<Preview, { kind: "text" }>;

export function LiteralText({ text }: { text: string }) {
	if (!text) return <p>Empty file</p>;
	const lines = text.split("\n", 2001);
	if (lines.length > 2000 || text.split("**", 1001).length > 1000) return <pre>{text}</pre>;
	return lines.map((line, i) => <div key={i} data-anchor={"line-" + i}>{line || "\n"}</div>);
}

export function PartialPreview() {
	return <p className="partial" role="alert">Partial preview · First 96 KiB only. Review the full evidence on Desktop before deciding.</p>;
}

export function CopyPreview({ content, close }: { content: TextPreview; close: () => void }) {
	return <Sheet title="Copy preview" close={close}>
		<label>Select to copy{content.truncated && " · Partial preview"}<textarea readOnly value={content.text} onFocus={e => e.target.select()} /></label>
	</Sheet>;
}

type Menu = "File actions" | "Saved versions" | "File details" | "Copy";
type Choice = { label: string; size: string; selected: boolean; choose?: () => void };

export function MarkdownReader({ ref, scope, name, content, close, back, details, status, versions, action, inline, pane, single, expandable, returnAnchor, children }: {
	scope: Scope; name: string; content?: TextPreview; close: () => void; back?: ReactNode; details: ReactNode;
	status?: string; versions?: Choice[]; action?: ReactNode; inline?: boolean; pane?: HTMLElement | null; single?: boolean; expandable?: boolean;
	ref?: RefObject<HTMLDivElement | null>; returnAnchor?: string; children?: ReactNode;
}) {
	const [source, showSource] = useView(scope, "source", false);
	const canExpand = expandable ?? !!(pane || inline);
	const [expanded, expand] = useState(false);
	const [selectedMenu, show] = useState<Menu>();
	// A fold can replace a pane with a modal while a menu is open. Child
	// layout effects run first, so mount the menu after the reader's showModal.
	const modal = expanded || !(pane || inline);
	const [sheetReady, setSheetReady] = useState(modal);
	useLayoutEffect(() => setSheetReady(modal), [modal]);
	const menu = modal && !sheetReady ? undefined : selectedMenu;
	const bar = useRef<HTMLDivElement>(null);
	const toggle = useRef<HTMLButtonElement>(null);
	const title = name.split("/").pop() || name;
	const suffix = title.match(/\.(?:md|markdown)$/i)?.[0] ?? "";
	const previous = useRef(expanded);
	useLayoutEffect(() => {
		if (previous.current !== expanded) toggle.current?.focus({ preventScroll: true });
		previous.current = expanded;
	}, [expanded]);
	// A copy sheet must never follow a changed or invalidated selection.
	useLayoutEffect(() => {
		if (!content && menu === "Copy") show(undefined);
	}, [content, menu]);
	const dismiss = () => show(undefined);
	const actions = () => show("File actions");
	const reader = <div ref={ref} className="beside-reader markdown-reader" role={single && !expanded ? "dialog" : undefined}
		aria-label={single && !expanded ? title : undefined}>
		<div ref={bar} className="bar file-heading markdown-heading">
			{back}
			<h2 aria-label={title} tabIndex={-1} title={title}>
				<bdi>{title.slice(0, title.length - suffix.length)}</bdi>{suffix}
			</h2>
			{canExpand && <button ref={toggle} className="ghost" aria-label={expanded ? "Return to pane" : "Expand document"}
				onClick={() => expand(!expanded)}>{expanded ? <Minimize2 /> : <WorkspaceIcon name="expand" />}</button>}
			<button className="ghost" aria-label="File actions" aria-haspopup="dialog" aria-expanded={!!menu}
				data-restore-focus={selectedMenu ? "" : undefined} onClick={actions}><MoreHorizontalIcon /></button>
			<button className="ghost" aria-label={"Close " + title} onClick={close}><XIcon /></button>
		</div>
		<div className={"reader" + (returnAnchor ? " queue-reader" : "")}>
			{children}
			{content?.truncated && <PartialPreview />}
			{content && <ReadingPane scope={source ? { ...scope, form: scope.form + "/source" } : scope} label="File contents" ordered>
				{source ? <article className="source"><LiteralText text={content.text} /></article> :
					<article className="document markdown-body"><FileMarkdown text={content.text} /></article>}
			</ReadingPane>}
		</div>
		{menu === "Copy" ? content && <CopyPreview content={content} close={dismiss} /> :
			menu && <Sheet key={menu} panel="files" anchorBar={bar} title={menu} close={menu === "File actions" ? dismiss : actions}>
				<div className="panel-list">
					{menu === "File actions" ? <>
						{content && <>
							<button className="ghost" onClick={() => show("Copy")}><Copy />Copy{content.truncated && " partial preview"}</button>
							<button className="ghost" onClick={() => { dismiss(); showSource(!source); }}>
								<FileCode />{source ? "Show Markdown" : "View source"}
							</button>
						</>}
						{!!versions?.length && <button className="ghost" onClick={() => show("Saved versions")}>
							<History />Saved versions<small>{status}</small>
						</button>}
						<button className="ghost" onClick={() => show("File details")}><Info />File details{!versions?.length && <small>{status}</small>}</button>
					</> : <>
						<strong>{menu}</strong>
						{menu === "File details" ? <>
							{details}
							{action && <div onClick={() => { dismiss(); expand(false); }}>{action}</div>}
						</> : versions?.map(row =>
							<button key={row.label} className="ghost" aria-pressed={row.selected} disabled={!row.choose}
								onClick={() => { dismiss(); row.choose?.(); }}>
								<FileText />{row.label}<small>{row.size}</small>{row.selected && <Check />}
							</button>)}
						<button className="ghost" onClick={actions}><ArrowLeft />Back to actions</button>
					</>}
				</div>
			</Sheet>}
	</div>;
	if (!expanded && pane) return createPortal(reader, pane);
	if (!expanded && inline) return reader;
	return <Sheet panel="markdown" title={title} returnAnchor={returnAnchor} close={canExpand && expanded ? () => expand(false) : close}>
		{reader}
	</Sheet>;
}
