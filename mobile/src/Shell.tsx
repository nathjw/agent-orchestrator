import { createContext, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { ChevronIcon, FileTextIcon, MessageSquareIcon, MoreHorizontalIcon } from "../../packages/product-ui/src/icons";
import logo from "../../frontend/assets/ao-logo.svg";
import { Appearance, useBack } from "./Surface";
import { useLeaveGuard, useView } from "./Workspace";
import { useWindow } from "./window";
import type { Host } from "./hosts";

const destinations = ["Inbox", "Tasks", "Queue", "More"] as const;
type Destination = typeof destinations[number];
export type TaskTab = "Summary" | "Team" | "Details" | "Chat" | "Run" | "Changes" | "Results";
export type Detail =
	| { kind: "task"; instance: string; agent: string; tab: TaskTab; version?: string;
		evidence?: string; gateRevision?: number; result?: { id: string; revision: number }; pr?: { url: string; number: number; checks: boolean };
		sessionId: string; agentInstance?: string; turnId?: string; messageId?: string; runId?: string; stepId?: string }
	| { kind: "item"; item: string; revision: string; createdAt?: string; edit?: boolean }
	| { kind: "brief"; lane?: string; origin?: string }
	| { kind: "settings"; page: string; group?: string };
export type Route = { page: Destination; detail?: Detail; compare?: boolean; reply?: boolean };
export interface Navigation {
	route: Route;
	select: (detail: Detail, row: HTMLElement) => void;
	open: (detail: Detail) => void;
	replace: (detail: Detail) => void;
	compare: () => void;
	back: () => boolean;
}
interface Screen {
	list: (navigation: Navigation) => ReactNode;
	detail?: (detail: Detail, navigation: Navigation) => ReactNode;
	overview?: () => ReactNode;
	beside?: (detail: Detail, navigation: Navigation) => ReactNode;
}

interface FrameProps {
	host?: Host;
	project?: string;
	switchContext?: () => void;
	nav?: ReactNode;
	children: ReactNode;
	dual?: boolean;
}

export function Frame({ host, project, switchContext, nav, children, dual }: FrameProps) {
	const [appearance, setAppearance] = useView({ project: "" }, "appearance", false);
	const size = useWindow();
	const spanning = dual && size.split;
	const short = size.short || size.ime;
	const bar = spanning && !size.horizontal ? size.safe : undefined;
	const connection = host?.status === "ONLINE" ? "Verified" : host?.status === "STALE" ? "Not checked" :
		host?.status === "OFFLINE" ? "Offline" : "Check connection";
	const context = <>
		<img src={logo} alt="" width="34" height="34" />
		<span><strong>{project || "Agent Orchestrator"}</strong>{host && <small>
			<b>{host.label}</b> · {connection}
		</small>}</span>
	</>;
	return <div className={"frame" + (switchContext ? " browsing" : "") + (short ? " short" : "") + (size.ime ? " ime" : "")} style={spanning ? undefined : size.safe}>
		<header style={bar}>
			{switchContext ? <button className="context" aria-label={"Switch project or host · " + project + " · " + host?.label + " · " + connection} onClick={switchContext}>{context}<ChevronIcon direction="down" /></button>
				: <div className="context">{context}</div>}
			<button className="ghost" aria-label="Appearance" onClick={() => setAppearance(true)}>
				<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7">
					<circle cx="12" cy="12" r="9" /><path fill="currentColor" d="M12 3a9 9 0 0 0 0 18Z" />
				</svg>
			</button>
		</header>
		{children}
		{nav && <nav style={bar} aria-label="Main">{nav}</nav>}
		{appearance && <Appearance close={() => setAppearance(false)} />}
	</div>;
}

export function Tabs<T extends string>({ tabs, current, select }: {
	tabs: readonly T[]; current: T; select: (tab: T) => void;
}) {
	return <div className="tabs" role="group" aria-label="Task view">
		{tabs.map(tab => <button key={tab} aria-pressed={current === tab} onClick={() => select(tab)}>{tab}</button>)}
	</div>;
}

const icons = { Inbox: MessageSquareIcon, Tasks: FileTextIcon, More: MoreHorizontalIcon,
	Queue: () => <svg viewBox="0 0 24 24" aria-hidden="true" stroke="currentColor" strokeWidth="1.7">
		<path d="M3 5h3m3 0h12M3 12h3m3 0h12M3 19h3m3 0h12" /></svg> };

export const Companion = createContext<{
	pane: HTMLDivElement | null; show: (close?: () => () => void) => void;
} | undefined>(undefined);

export function Shell({ host, project, screens, switchContext, needsAttention, onExit, banner, attentionCount, otherCount, incomplete }: {
	host: Host; project: { id: string; label: string }; screens: Partial<Record<Destination, Screen>>;
	attentionCount?: number; otherCount?: number; incomplete?: boolean;
	switchContext?: () => void; needsAttention?: boolean; onExit?: () => boolean; banner?: ReactNode;
}) {
	const scope = { project: project.id };
	const available = destinations.filter(page => screens[page]);
	// A foreground refresh can change attention counts without navigating.
	const [home] = useState<Destination>(() => needsAttention && screens.Inbox ? "Inbox" : screens.Tasks ? "Tasks" : available[0]);
	const [history, save, currentHistory] = useView<Route[]>(scope, "history", [{ page: home }]);
	const [collapsed, collapse] = useView(scope, "collapsed", false);
	const route = history.at(-1) ?? { page: home };
	const screen = screens[route.page] ?? screens[home]!;
	const detail = route.detail;
	const compare = !!(route.compare && screen.beside);
	const size = useWindow();
	const [editing, setEditing] = useView(scope, "editing", false);
	const trigger = useRef<HTMLElement | null>(null);
	const [pane, setPane] = useState<HTMLDivElement | null>(null);
	const [preview, showPreview] = useState<() => void>();
	// Keep both snapshots mounted offline. On recreation the saved route
	// must enable the portal before its child can register a preview.
	const compactReply = !size.split && route.reply;
	const foldedReply = compactReply && !!preview;
	const overview = !detail && size.split && screen.overview;
	const dual = !!overview || !!detail && (compare || !!preview || !collapsed) && size.split;
	const before = history.slice(0, -1);
	const content = useRef<HTMLDivElement>(null);
	function setReply(reply: boolean) {
		if (reply === !!route.reply || currentHistory() !== history) return;
		save([...before, { ...route, reply }]);
	}
	const guard = useLeaveGuard();
	function back() {
		if (!guard) return pop();
		let handled = true;
		guard(() => { handled = pop(); });
		return handled;
	}
	function pop() {
		if (preview) {
			// Removing a focused portal need not fire blur. Only the folded
			// reply keeps the companion available for the next unfold.
			setReply(false);
			if (!compactReply) preview();
			return true;
		}
		if (compare) { setEditing(false); save([...before, { ...route, compare: false }]); }
		else if (before.length) save(before);
		else return onExit?.() ?? false;
		return true;
	}
	useBack(back);
	const navigation: Navigation = {
		route, back: pop,
		// A master-list selection starts a new detail stack, even when the
		// other pane is several levels deep in a previous task.
		select: (next, row) => {
			trigger.current = row;
			setEditing(false);
			save([{ page: route.page }, { page: route.page, detail: next }]);
		},
		open: next => {
			if (!detail && document.activeElement instanceof HTMLElement) trigger.current = document.activeElement;
			save([...history, { page: route.page, detail: next }]);
		},
		replace: next => {
			const parent = before.at(-1);
			if (next.kind === "task" && next.tab === "Chat" && parent?.detail?.kind === "task" &&
				parent.detail.tab === "Chat" && parent.detail.instance === next.instance && parent.detail.agent === next.agent) {
				// Pop the evidence screen, keeping any newly selected file version.
				setEditing(false);
				save([...before.slice(0, -1), { ...parent, detail: next }]);
				return;
			}
			save([...before, { page: route.page, detail: next, compare: next.kind === "task" && next.tab !== "Chat" && compare }]);
		},
		compare: () => save([...before, { ...route, compare: !compare }]),
	};
	const showSide = foldedReply || !!preview && dual || compare && (dual || editing);
	const showDetail = !!overview || !!detail && (!showSide || dual);
	const showList = !detail || (dual && !compare && !preview);
	const previous = useRef(route);
	useLayoutEffect(() => {
		if (previous.current === route) return;
		const prior = previous.current.detail;
		const changed = previous.current.page !== route.page || prior?.kind !== detail?.kind ||
			(prior?.kind === "task" && detail?.kind === "task" &&
				(prior.instance !== detail.instance || prior.agent !== detail.agent)) ||
			(prior?.kind === "item" && detail?.kind === "item" && prior.item !== detail.item) ||
			previous.current.compare !== route.compare;
		previous.current = route;
		if (!changed) return;
		if (!detail && trigger.current?.isConnected && trigger.current !== document.body) {
			trigger.current.focus({ preventScroll: true });
			trigger.current = null;
		} else {
			content.current?.querySelector<HTMLElement>(showDetail && detail ? ".primary" : ".master")?.focus({ preventScroll: true });
		}
	}, [route, detail, showDetail]);

	const count = attentionCount === undefined ? incomplete ? "count unavailable" : "" :
		attentionCount + " open in " + project.label + (otherCount ? ", " + otherCount + " in other projects" : "") +
		(incomplete ? ", count unconfirmed" : "");
	return <Frame host={host} project={project.label} switchContext={switchContext && guard ? () => guard(switchContext) : switchContext} dual={dual}
		nav={available.map(page => {
			const Icon = icons[page];
			return <button key={page} aria-label={page === "Inbox" && count ? "Inbox · " + count : undefined} aria-current={route.page === page ? "page" : undefined}
				onClick={() => { trigger.current = null; save([{ page }]); }}><span className="nav-icon"><Icon />
					{page === "Inbox" && (attentionCount || otherCount || incomplete) ? <b aria-hidden="true">
						{incomplete ? "?" : attentionCount || "•"}</b> : null}</span>{page}</button>;
		})}>
		<div className="workspace">
			<span className="inbox-announce" aria-live="polite" aria-atomic="true">{count}</span>
			{/* Keep the split grid aligned with the physical hinge. */}
			{!dual && banner}
			<div ref={content} className={"panes" + (dual ? " dual" : "") + (size.horizontal ? " vertical" : "")}
				style={dual ? size.grid : undefined}
				onFocusCapture={event => {
					if (size.split) setReply(event.target.matches(".companion .chat :is(textarea,input)"));
				}}
				onBlurCapture={event => { if (size.split && event.relatedTarget) setReply(false); }}>
				<div className="pane master" hidden={!showList} tabIndex={-1} role="region" aria-label={route.page}>
					{screen.list(navigation)}
				</div>
				<div ref={setPane} className="pane companion" hidden={!showSide} role="region" aria-label="Alongside"
					onFocusCapture={event => { if (dual) setEditing(event.target.matches("textarea,input")); }}
					onBlurCapture={event => { if (dual && event.relatedTarget) setEditing(false); }}>
					{showSide && !dual && <button className="ghost back-to-evidence" onClick={back}>Back to evidence</button>}
					{compare && detail && screen.beside?.(detail, navigation)}
				</div>
				<div className="pane primary" hidden={!showDetail} tabIndex={-1} role="region" aria-label="Detail">
					{dual && banner}
					{overview && overview()}
					{detail && <>
						<div className="bar">
							<button className="ghost" onClick={back}><ChevronIcon direction="right" />{route.page === "Queue" && detail.kind === "item" && !before.at(-1)?.detail ? "Back to lanes" : "Back"}</button>
							{size.split && !compare && !preview && <button className="ghost" onClick={() => collapse(!collapsed)}>
								{collapsed ? "Show list" : "Hide list"}</button>}
						</div>
						<Companion.Provider value={size.split || compactReply ? { pane, show: showPreview } : undefined}>
							{screen.detail?.(detail, navigation)}
						</Companion.Provider>
					</>}
				</div>
			</div>
		</div>
	</Frame>;
}
