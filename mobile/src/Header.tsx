import { BusyIcon } from "./BusyIcon";
import { Archive, Bell, Check, CircleCheck, CirclePause, FileDiff, FileText, FolderOpen, Inbox, Info, LayoutDashboard, ListChecks, ListOrdered, MessageCircle, Users, Workflow, type LucideIcon } from "lucide-react";
import { Children, createContext, useCallback, useContext, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { ChevronIcon, MoreHorizontalIcon, XIcon } from "../../packages/product-ui/src/icons";
import { formatTokenCount } from "../../packages/product-ui/src/formatting";
import type { Conversation } from "./client";
import { HeaderProgress, TaskProgress, useDelayedNotice } from "./Status";
import { Sheet } from "./Surface";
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
	success?: string;
	title: HTMLElement;
	meter: HTMLElement | null;
	views: HTMLElement | null;
	more: HTMLElement | null;
	registerAction: () => () => void;
	reply?: HTMLTextAreaElement;
	choose: (panel?: Panel) => void;
	project: string;
	chatProgress?: string;
	setChatProgress: (label?: string) => void;
	host: Host;
	width: number;
	searching: boolean;
	search: (value: boolean) => void;
}

type ConnectionPhase = "checking" | "offline" | "stale";
export const Connection = createContext<{
	phase?: ConnectionPhase;
	background?: boolean;
	editor?: boolean;
	setEditor?: (open: boolean) => void;
	banner?: ReactNode;
}>({});
export const reconnecting = "Reconnecting · Drafts only";

export function connectionProgress(phase?: ConnectionPhase, progress?: string) {
	return phase === "checking" ? reconnecting : phase ? undefined : progress;
}

export function ConnectionSpinner() {
	return <BusyIcon className="connection-spinner" aria-hidden />;
}

const SlotsContext = createContext<Slots | null>(null);

// Keep the list mounted for its live snapshot and scroll anchor. Only the
// foreground route may contribute controls, including in a two-pane layout.
export function HeaderScope({ active, children }: { active: boolean; children: ReactNode }) {
	const slots = useContext(SlotsContext);
	return <SlotsContext.Provider value={active ? slots : null}>{children}</SlotsContext.Provider>;
}

// Count contributors without rendering hidden buttons or loading menu data.
function useMenuSlots(contributes: boolean) {
	const slots = useContext(SlotsContext);
	const register = slots?.registerAction;
	useLayoutEffect(() => contributes ? register?.() : undefined, [contributes, register]);
	return slots;
}

// The conversation contributes the first action even when its parent
// screen also contributes task actions. Read choices only while visible.
export function useChatMenu(contributes = false) {
	const slots = useMenuSlots(contributes);
	return { moreOpen: !!slots?.more, viewsOpen: !!slots?.views, target: slots?.more?.firstElementChild, reply: slots?.reply, host: slots?.host, close: slots?.choose };
}

export function HeaderOptions({ children, more = false, section = "actions" }: {
	children: ReactNode; more?: boolean; section?: "settings" | "actions" | "agents" | "reply" | "queue" | "links";
}) {
	const slots = useMenuSlots(more && Children.toArray(children).length > 0);
	const target = more ? slots?.more?.querySelector(".menu-" + section) : slots?.views;
	return target && createPortal(<div onClick={event => {
		if ((event.target as Element).closest("button:enabled")) slots?.choose();
	}}>{children}</div>, target);
}

export function ChatContext({ usage, progress }: Pick<Conversation, "usage"> & { progress?: string }) {
	const slots = useContext(SlotsContext);
	const setProgress = slots?.setChatProgress;
	useLayoutEffect(() => {
		if (!setProgress || !progress) return;
		setProgress(progress);
		return () => setProgress();
	}, [setProgress, progress]);
	if (!slots?.meter || !usage) return null;
	const { contextUsed: used, contextWindow: capacity } = usage;
	if (!Number.isSafeInteger(used) || used < 0 || !Number.isSafeInteger(capacity) || capacity < 0 || !capacity && !used) return null;
	const count = (value: number) => formatTokenCount(value).replace(/ tok$/, "").replace(/K$/, "k");
	const exact = used.toLocaleString("en");
	return createPortal(<span className="chat-context" role="img"
		aria-label={capacity ? `Context · ${exact} of ${capacity.toLocaleString("en")} tokens used` :
			`Context · ${exact} tokens used, capacity unknown`}>
		{count(used)}{capacity > 0 && " / " + count(capacity)}
	</span>, slots.meter);
}

const viewIcons: Record<string, LucideIcon> = {
	Overview: LayoutDashboard,
	Chat: MessageCircle, Run: Workflow, Changes: FileDiff, Results: FolderOpen, Team: Users, Details: Info,
	All: ListChecks, "On hold": CirclePause, Archived: Archive, "Needs you": Bell, Current: ListOrdered, Files: FileText, Inbox,
};

export function ViewIcon({ name }: { name: string }) {
	const Icon = viewIcons[name] ?? ListChecks;
	return <Icon />;
}

export function Views<T extends string>({ label, tabs, current, select, descriptions, children }: {
	label: string; tabs: readonly T[]; current: T; select: (tab: T) => void;
	descriptions?: Partial<Record<T, string>>; children?: ReactNode;
}) {
	return <HeaderOptions><div role="group" aria-label={label} className={descriptions && "described-views"}>
		{tabs.map(tab => <button className="ghost" key={tab} aria-pressed={current === tab}
			aria-label={descriptions && tab} aria-description={descriptions?.[tab]}
			onClick={() => select(tab)}><ViewIcon name={tab} />{tab}{descriptions?.[tab] && <small>{descriptions[tab]}</small>}{tab === current && <Check className="selected-mark" />}</button>)}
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

export function ScreenHeader({ title, state, info, search, action, children, compact, notice, indicator, progress, picker = true }: {
	title: string; state?: string; picker?: boolean; notice?: string; progress?: string; indicator?: ReactNode; compact?: boolean; info?: ReactNode; search?: Search;
	action?: { label: string; icon?: ReactNode; disabled?: boolean; run: () => void };
	children?: ReactNode;
}) {
	const slots = useContext(SlotsContext);
	const { phase, editor } = useContext(Connection);
	const taskProgress = useContext(TaskProgress);
	const captionClass = taskProgress === null ? "context" : "context task-caption";
	const busy = useDelayedNotice(slots && !editor ? connectionProgress(phase, progress ?? slots.chatProgress ?? taskProgress ?? undefined) : undefined);
	if (!slots) return null;
	const { project, host, width, choose } = slots;
	const status = busy || (phase === "stale" ? "Last known data · Drafts only" :
		!phase && host.status !== "ONLINE" ? connection(host) : undefined);
	const subtitle = [status, state, !compact && project !== title && project, !compact && host.label].filter(Boolean);
	const overflow = !action?.icon && width < (search ? 310 : 320);
	// Shell owns the single live announcement. When the subtitle is in use,
	// keep its full width and place the confirmation beside the title.
	const occupied = notice || status || indicator;
	const success = slots.success && <small aria-hidden className="header-success">
		<CircleCheck /><span>{slots.success}</span>
	</small>;
	const heading = <strong role="heading" aria-level={1}>{title}</strong>;
	// A selector opened on the cover stays operable while unfolding.
	const dropdown = children && (picker || slots.views);
	const inline = busy && dropdown && !indicator;
	const caption = <span>{inline || occupied && success ? <span className="connection-title">
		{heading}{inline && <ChevronIcon direction="down" />}{occupied && success}
	</span> : heading}
		{(notice || status) ? <small>{busy ? <HeaderProgress label={busy} line={taskProgress !== null} /> : status || notice}</small> : !occupied && success}</span>;
	return <>
		{createPortal(search && slots.searching ?
			<>
				{status && <span role="status" className="search-connection">{busy ? <ConnectionSpinner /> : <Info aria-hidden />}<span className="sr-only">{status}</span></span>}
				{success}
				<SearchField {...search} close={() => slots.search(false)} />
			</> : <>
				{dropdown ? <button className={captionClass} aria-label={["Choose view", title, ...subtitle].join(" · ")}
					aria-haspopup="dialog" aria-expanded={!!slots.views} onClick={event => {
						event.currentTarget.focus({ preventScroll: true });
						choose("Views");
					}}>{indicator ? <span className="indicated-title">
						<span>{caption}<ChevronIcon direction="down" /></span>{indicator}
					</span> : <>{caption}{!inline && <ChevronIcon direction="down" />}</>}
				</button> : <div className={captionClass} aria-description={state}>{caption}</div>}
				{search && <button className="ghost" aria-label="Search" onClick={() => slots.search(true)}>
					<svg aria-hidden="true" viewBox="0 0 24 24" stroke="currentColor" strokeWidth="1.8" fill="none">
						<circle cx="10" cy="10" r="7" /><path d="m15 15 6 6" />
					</svg>
				</button>}
				{action && !overflow && <button className={action.icon ? "ghost" : "ghost text-action"} aria-label={action.label}
					disabled={action.disabled} onClick={action.run}>{action.icon ?? action.label}</button>}
			</>, slots.title)}
		{info && <HeaderOptions>{info}</HeaderOptions>}
		{action && (overflow || slots.searching) && <HeaderOptions more>
			<button className="ghost" disabled={action.disabled} onClick={action.run}>{action.icon}{action.label}</button>
		</HeaderOptions>}
		{children}
	</>;
}

export function Frame({ host, project, success, children, dual, drawer, hideMore, preview, badge, count, back, editor, more, searching, search, dismissPanels }: {
	host?: Host; project?: string; success?: string; children: ReactNode; dual?: boolean; drawer?: ReactNode; badge?: ReactNode;
	preview?: boolean; hideMore?: boolean; count?: string; back?: { label: string; run: () => void }; editor?: boolean; more?: ReactNode;
	dismissPanels?: boolean; searching?: boolean; search?: (value: boolean) => void;
}) {
	const [panel, choose] = useState<Panel>();
	const [chatProgress, setChatProgress] = useState<string>();
	const [actions, setActions] = useState(0);
	const registerAction = useCallback(() => {
		setActions(n => n + 1);
		return () => setActions(n => n - 1);
	}, []);
	const showMore = !!search && !editor && !hideMore && (!!more || actions > 0);
	useLayoutEffect(() => {
		if (!showMore && panel === "More") choose(undefined);
	}, [showMore, panel]);
	useLayoutEffect(() => {
		if (dismissPanels) choose(undefined);
	}, [dismissPanels]);
	const reply = useRef<HTMLTextAreaElement | undefined>(undefined);
	const [title, setTitle] = useState<HTMLDivElement | null>(null);
	const [meter, setMeter] = useState<HTMLDivElement | null>(null);
	const [options, setOptions] = useState<HTMLDivElement | null>(null);
	const size = useWindow();
	const spanning = dual && size.split;
	const bar = spanning && !size.horizontal ? size.safe : undefined;
	const titlePane = spanning ? size.spanningHeader : size.safe;
	const wasSearching = useRef(searching);
	useLayoutEffect(() => {
		if (wasSearching.current && !searching) {
			title?.querySelector<HTMLButtonElement>('[aria-label="Search"]')?.focus({ preventScroll: true });
		}
		wasSearching.current = searching;
	}, [searching, title]);
	const slots = host && title && project && search ? {
		title, meter, success, chatProgress, setChatProgress, registerAction, views: panel === "Views" ? options : null, more: panel === "More" ? options : null,
		reply: panel === "More" ? reply.current : undefined, choose, project, host, width: size.width / size.scale, searching: !!searching, search,
	} : null;
	return <div className={"frame" + (drawer || back || search ? " browsing" : "") + (size.short || size.ime ? " short" : "") +
		(size.ime ? " ime" : "")} style={spanning ? undefined : size.safe}>
		<header style={bar} className={preview ? "preview-bar" : undefined}>
			{drawer && !editor && <button className="ghost" aria-label="Menu" aria-description={count} onClick={event => {
				event.currentTarget.focus({ preventScroll: true });
				choose("Menu");
			}}>
				<span className="nav-icon"><svg viewBox="0 0 24 24" aria-hidden="true" stroke="currentColor" strokeWidth="1.7">
					<path d="M3 6h18M3 12h18M3 18h18" /></svg>{badge}</span>
			</button>}
			{back && <button className="ghost" aria-label={back.label} onClick={back.run}>
				{editor ? <XIcon /> : <WorkspaceIcon name="back" />}
			</button>}
			<div className="header-slot" ref={setTitle}>
				{!drawer && !search && <div className="context"><span><strong>{project || host?.label || "Agent Orchestrator"}</strong>
					{host && <small>{connection(host)}</small>}</span></div>}
			</div>
			<div className="context-slot" ref={setMeter} />
			{showMore && <button className="ghost" aria-label="More"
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
		{panel && <Sheet key={panel} title={panel} panel={panel === "Menu" ? "drawer" : "options"}
			titlePane={panel === "Views" ? titlePane : undefined}
			pending={panel !== "Menu" && !options} close={() => choose(undefined)}>
			<div className="panel-list" onClick={event => {
				if ((event.target as Element).closest("button:enabled")) choose(undefined);
			}}>
				{panel === "Menu" ? drawer : <>
					<div ref={setOptions} className={panel === "More" ? "panel-options more" : "panel-options"}>
						{panel === "More" && <>
							<div className="menu-chat" />
							<div className="menu-settings" />
							<div className="menu-actions" />
							<div className="menu-agents" />
							<div className="menu-reply" />
							<div className="menu-queue" />
							<div className="menu-links" />
							{more}
						</>}
					</div>
				</>}
			</div>
		</Sheet>}
	</div>;
}
