import { ArrowLeft, Check, Copy, File, FileCode, FileText, History, Info } from "lucide-react";
import { useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { MoreHorizontalIcon } from "../../packages/product-ui/src/icons";
import { Download, type DownloadSource } from "./Download";
import type { ReadingText } from "./MarkdownReader";
import { Sheet } from "./Surface";
import { useView, type Scope } from "./Workspace";

type Menu = "File actions" | "Saved versions" | "File details" | "File information" | "Copy" | "Reading controls";
type Choice = { version: number; latest: boolean; size: string; selected: boolean; choose?: () => void; download?: DownloadSource };
export type FileOptions = {
	download?: DownloadSource; stale?: () => void; versions?: Choice[]; details: ReactNode; status?: string; action?: ReactNode;
};

export function useFileMenu() {
	const [menu, show] = useState<Menu>();
	const bar = useRef<HTMLDivElement>(null);
	const open = () => show("File actions");
	const dismiss = () => show(undefined);
	const button = <button className="ghost" aria-label="File actions" aria-haspopup="dialog" aria-expanded={!!menu}
		data-restore-focus={menu ? "" : undefined} onClick={open}><MoreHorizontalIcon /></button>;
	return { menu, show, bar, open, dismiss, button };
}

export function CopyPreview({ content, close }: { content: ReadingText; close: () => void }) {
	const portion = content.windows?.sections;
	return <Sheet title="Copy preview" close={close}>
		<label>Select to copy{portion ? " · Loaded sections" : content.truncated && " · Partial preview"}<textarea readOnly value={portion?.map(s => s.text).join("") ?? content.text} onFocus={e => e.target.select()} /></label>
	</Sheet>;
}

export function ZoomControls({ scope, children }: { scope: Scope; children?: ReactNode }) {
	const [zoom, scale] = useView(scope, "zoom", 100);
	return <div className="reader-tools">
		<button className="ghost" aria-label="Zoom out" disabled={zoom <= 75} onClick={() => scale(zoom - 25)}>−</button>
		<button className="ghost" aria-label="Reset zoom" onClick={() => scale(100)}>{zoom}%</button>
		<button className="ghost" aria-label="Zoom in" disabled={zoom >= 300} onClick={() => scale(zoom + 25)}>+</button>
		{children}
	</div>;
}

export function UnavailablePreview({ download, children }: { download: DownloadSource; children?: ReactNode }) {
	return <div className="no-preview">
		<File aria-hidden />
		<strong>Preview unavailable</strong>
		<small>You can still save the original file.</small>
		<Download source={download} display="fallback" />
		{children}
	</div>;
}

export function FileMenu({ controls, scope, content, image, imageAnchor, source, toggleSource, download, stale, versions, status, details, action, onAction, archive }: FileOptions & {
	controls: ReturnType<typeof useFileMenu>; scope: Scope; content?: ReadingText; image?: boolean; imageAnchor?: RefObject<HTMLButtonElement | null>;
	archive?: { reading?: boolean; toggleReading?: () => void }; source?: boolean; toggleSource?: () => void; onAction?: () => void;
}) {
	const { menu, show, dismiss, open, bar } = controls;
	useLayoutEffect(() => {
		if (!content && (menu === "Copy" || menu === "Reading controls")) dismiss();
	}, [content, menu]);
	if (!menu) return null;
	if (menu === "Copy") return content && <CopyPreview content={content} close={dismiss} />;
	if (menu === "File information") return <Sheet small title={menu} close={dismiss}>{details}</Sheet>;
	const extra = action && <div onClick={() => { dismiss(); onAction?.(); }}>{action}</div>;
	return <Sheet key={menu} panel="files" anchorBar={image ? imageAnchor : imageAnchor ?? bar} title={menu} close={menu === "File actions" ? dismiss : open}>
		<div className="panel-list">
			{menu === "File actions" ? <>
				{download && <Download source={download} display="row" stale={stale} close={dismiss} />}
				{content && <>
					<button className="ghost" onClick={() => show("Copy")}><Copy />Copy{content.windows ? " loaded sections" : content.truncated && " partial preview"}</button>
					{toggleSource ? <button className="ghost" onClick={() => { dismiss(); toggleSource(); }}>
						<FileCode />{source ? "Show Markdown" : "View source"}
					</button> : <button className="ghost" onClick={() => show("Reading controls")}><FileText />Reading controls</button>}
				</>}
				{archive?.toggleReading && <button className="ghost" onClick={() => { dismiss(); archive.toggleReading?.(); }}>
					<FileText />{archive.reading ? "Hide reading controls" : "Reading controls"}
				</button>}
				{image || archive ? <>
					{versions?.map(row => <button className="ghost" key={row.version} aria-pressed={row.selected} disabled={!row.choose}
						onClick={() => { dismiss(); row.choose?.(); }}>
						{row.selected ? <Check /> : <History />}Version {row.version}{row.latest && <small>Latest</small>}
					</button>)}
					{extra}
					<button className="ghost" onClick={() => show(archive ? "File details" : "File information")}>
						<Info />{archive ? "File details" : "File information"}
					</button>
				</> : <>
					{!!versions?.length && <button className="ghost" onClick={() => show("Saved versions")}>
						<History />Saved versions<small>{status}</small>
					</button>}
					<button className="ghost" onClick={() => show("File details")}><Info />File details{!versions?.length && <small>{status}</small>}</button>
				</>}
			</> : <>
				<strong>{menu}</strong>
				{menu === "File details" ? <>{details}{!archive && extra}</> :
					menu === "Reading controls" ? <ZoomControls scope={scope} /> : versions?.map(row =>
						<div className="file-version" key={row.version}>
							<button className="ghost" aria-pressed={row.selected} disabled={!row.choose} onClick={() => { dismiss(); row.choose?.(); }}>
								{row.selected ? <Check /> : <History />}
								<span><strong>Version {row.version}</strong> <small>{row.latest ? "Latest" : "Saved"} · {row.size}</small></span>
							</button>
							{row.download && <Download source={row.download} display="version" close={dismiss} />}
						</div>)}
				<button className="ghost" onClick={open}><ArrowLeft />Back to actions</button>
			</>}
		</div>
	</Sheet>;
}
