import { createContext, useContext, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { ChevronIcon, MoreHorizontalIcon, XIcon } from "../../packages/product-ui/src/icons";
import { Appearance, Sheet } from "./Surface";
import { useView, type Scope } from "./Workspace";
import type { Host } from "./hosts";
import { WorkspaceIcon } from "./WorkspaceIcon";
import { useWindow } from "./window";

export function connection(host: Host) {
	return host.status === "ONLINE" ? "Verified" : host.status === "STALE" ? "Not checked" :
		host.status === "OFFLINE" ? "Offline" : host.status === "REVOKED" ? "Revoked" :
		host.status === "INCOMPATIBLE" ? "Incompatible" : "Check connection";
}

type Panel = "Menu" | "Views" | "More";
interface Slots {
	title: HTMLElement;
	views: HTMLElement | null;
	more: HTMLElement | null;
	reply?: HTMLTextAreaElement;
	choose: (panel?: Panel) => void;
	project: string;
	host: Host;
	width: number;
	searching: boolean;
	search: (value: boolean) => void;
}

const SlotsContext = createContext<Slots | null>(null);

// Keep the list mounted for its live snapshot and scroll anchor. Only the
// foreground route may contribute controls, including in a two-pane layout.
export function HeaderScope({ active, children }: { active: boolean; children: ReactNode }) {
	const slots = useContext(SlotsContext);
	return <SlotsContext.Provider value={active ? slots : null}>{children}</SlotsContext.Provider>;
}

// The conversation contributes the first action even when its parent
// screen also contributes task actions. Read choices only while visible.
export function useChatMenu() {
	const slots = useContext(SlotsContext);
	return { viewsOpen: !!slots?.views, target: slots?.more?.firstElementChild, reply: slots?.reply, host: slots?.host, close: slots?.choose };
}

export function HeaderOptions({ children, more = false }: { children: ReactNode; more?: boolean }) {
	const slots = useContext(SlotsContext);
	const target = more ? slots?.more : slots?.views;
	return target && createPortal(<div onClick={event => {
		if ((event.target as Element).closest("button:enabled")) slots?.choose();
	}}>{children}</div>, target);
}

export function Views<T extends string>({ label, tabs, current, select, descriptions, children }: {
	label: string; tabs: readonly T[]; current: T; select: (tab: T) => void;
	descriptions?: Partial<Record<T, string>>; children?: ReactNode;
}) {
	return <HeaderOptions><div role="group" aria-label={label} className={descriptions && "described-views"}>
		{tabs.map(tab => <button className="ghost" key={tab} aria-pressed={current === tab}
			aria-label={descriptions && tab} aria-description={descriptions?.[tab]}
			onClick={() => select(tab)}>{tab}{descriptions?.[tab] && <small>{descriptions[tab]}</small>}</button>)}
		{children}
	</div></HeaderOptions>;
}

interface Search {
	scope: Scope; label: string; value: string; exclusive?: boolean; change: (value: string) => void;
}

function SearchField({ scope, label, value, change, close, exclusive }: Search & { close: () => void }) {
	const [range, save] = useView<number[]>(scope, "selection", []);
	const field = useRef<HTMLInputElement>(null);
	useLayoutEffect(() => {
		const input = field.current!;
		if (document.querySelector("dialog[open]")) return;
		input.focus({ preventScroll: true });
		if (range.length) input.setSelectionRange(range[0], range[1]);
	}, []);
	return <>
		<input ref={field} className={exclusive ? "exclusive-search" : undefined} type="search" maxLength={160} aria-label={label} placeholder={label} autoComplete="off"
			value={value} onChange={e => change(e.target.value)}
			onSelect={e => save([e.currentTarget.selectionStart ?? 0, e.currentTarget.selectionEnd ?? 0])} />
		{exclusive && value && <button className="ghost" aria-label="Clear search" onClick={() => {
			change("");
			field.current?.focus();
		}}>Clear</button>}
		<button className="ghost" aria-label="Close search" onClick={close}><XIcon /></button>
	</>;
}

export function ScreenHeader({ title, state, info, search, action, children, compact }: {
	title: string; state?: string; compact?: boolean; info?: ReactNode; search?: Search;
	action?: { label: string; icon?: ReactNode; disabled?: boolean; run: () => void };
	children?: ReactNode;
}) {
	const slots = useContext(SlotsContext);
	if (!slots) return null;
	const { project, host, width, choose } = slots;
	const subtitle = [host.status !== "ONLINE" && connection(host), state, !compact && project !== title && project, !compact && host.label].filter(Boolean);
	const overflow = width < (search ? 310 : action && !action.icon ? 320 : 265);
	return <>
		{createPortal(search && slots.searching ?
			<SearchField {...search} close={() => slots.search(false)} /> : <>
				<button className="context" aria-label={"Choose view · " + title + " · " + subtitle.join(" · ")}
					onClick={() => choose("Views")}>
					<span>
						<strong role="heading" aria-level={1}>{title}</strong>
						<small>{subtitle.map((part, i) => <span key={i}>{i > 0 && " · "}<bdi>{part}</bdi></span>)}</small>
					</span>
					<ChevronIcon direction="down" />
				</button>
				{search && <button className="ghost" aria-label="Search" onClick={() => slots.search(true)}>
					<svg aria-hidden="true" viewBox="0 0 24 24" stroke="currentColor" strokeWidth="1.8" fill="none">
						<circle cx="10" cy="10" r="7" /><path d="m15 15 6 6" />
					</svg>
				</button>}
				{action && !overflow && <button className={action.icon ? "ghost" : "ghost text-action"} aria-label={action.label}
					disabled={action.disabled} onClick={action.run}>{action.icon ?? action.label}</button>}
			</>, slots.title)}
		<HeaderOptions><strong>{title}</strong>{info}</HeaderOptions>
		{action && (overflow || slots.searching) && <HeaderOptions more>
			<button className="ghost" disabled={action.disabled} onClick={action.run}>{action.icon}{action.label}</button>
		</HeaderOptions>}
		{children}
	</>;
}

export function Frame({ host, project, children, dual, drawer, hideMore, preview, badge, count, back, editor, more, searching, search }: {
	host?: Host; project?: string; children: ReactNode; dual?: boolean; drawer?: ReactNode; badge?: ReactNode;
	preview?: boolean; hideMore?: boolean; count?: string; back?: { label: string; run: () => void }; editor?: boolean; more?: ReactNode;
	searching?: boolean; search?: (value: boolean) => void;
}) {
	const [appearance, showAppearance] = useView({ project: "" }, "appearance", false);
	const [panel, choose] = useState<Panel>();
	const reply = useRef<HTMLTextAreaElement | undefined>(undefined);
	const [title, setTitle] = useState<HTMLDivElement | null>(null);
	const [options, setOptions] = useState<HTMLDivElement | null>(null);
	const size = useWindow();
	const spanning = dual && size.split;
	const bar = spanning && !size.horizontal ? size.safe : undefined;
	const wasSearching = useRef(searching);
	useLayoutEffect(() => {
		if (wasSearching.current && !searching) {
			title?.querySelector<HTMLButtonElement>('[aria-label="Search"]')?.focus({ preventScroll: true });
		}
		wasSearching.current = searching;
	}, [searching, title]);
	const slots = host && title && project && search ? {
		title, views: panel === "Views" ? options : null, more: panel === "More" ? options : null,
		reply: panel === "More" ? reply.current : undefined, choose, project, host, width: size.width / size.scale, searching: !!searching, search,
	} : null;
	return <div className={"frame" + (drawer || back || search ? " browsing" : "") + (size.short || size.ime ? " short" : "") +
		(size.ime ? " ime" : "")} style={spanning ? undefined : size.safe}>
		<header style={bar} className={preview ? "preview-bar" : undefined}>
			{drawer && !editor && !preview && <button className="ghost" aria-label="Menu" aria-description={count} onClick={() => choose("Menu")}>
				<span className="nav-icon"><svg viewBox="0 0 24 24" aria-hidden="true" stroke="currentColor" strokeWidth="1.7">
					<path d="M3 6h18M3 12h18M3 18h18" /></svg>{badge}</span>
			</button>}
			{back && <button className="ghost" aria-label={back.label} onClick={back.run}>
				{editor ? <XIcon /> : preview ? <WorkspaceIcon name="back" /> : <ChevronIcon direction="right" style={{ transform: "rotate(180deg)" }} />}
			</button>}
			<div className="header-slot" ref={setTitle}>
				{!drawer && !search && <div className="context"><span><strong>{project || host?.label || "Agent Orchestrator"}</strong>
					{host && <small>{connection(host)}</small>}</span></div>}
			</div>
			{!editor && !hideMore && <button className="ghost" aria-label="More"
				onPointerDown={() => {
					// A task sheet can return to the reply that had focus before More.
					const field = document.activeElement;
					reply.current = field instanceof HTMLTextAreaElement && field.closest(".reply") ? field : undefined;
				}} onClick={event => {
					if (!event.detail) reply.current = undefined;
					choose("More");
				}}><MoreHorizontalIcon /></button>}
		</header>
		<SlotsContext.Provider value={slots}>{children}</SlotsContext.Provider>
		{panel && <Sheet title={panel} panel={panel === "Menu" ? "drawer" : "options"}
			pending={panel !== "Menu" && !options} close={() => choose(undefined)}>
			<div className="panel-list" onClick={event => {
				if ((event.target as Element).closest("button:enabled")) choose(undefined);
			}}>
				{panel === "Menu" ? drawer : <>
					<div ref={setOptions} className="panel-options"><div /></div>
					{panel === "Views" && host && <small>{project} · {host.label} · {connection(host)}<br />{host.address}</small>}
					{panel === "More" && <>{more}<button className="ghost" onClick={() => showAppearance(true)}>Appearance</button></>}
				</>}
			</div>
		</Sheet>}
		{appearance && <Appearance close={() => showAppearance(false)} />}
	</div>;
}
