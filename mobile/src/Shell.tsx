import { createContext, useCallback, useContext, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { Check, CircleCheck, ChevronsUpDown, Inbox, ListChecks, ListOrdered, PanelLeft, Zap } from "lucide-react";
import logo from "../../frontend/assets/ao-logo.svg";
import type { PairedClient } from "./client";
import { hasChatPin } from "./discovery";
import { Frame, HeaderScope, connection } from "./Header";
import type { DeletedItem } from "./queueActions";
import { useQueueFocus, useQueueNotice } from "./useQueue";
import { useBack } from "./Surface";
import { useLeaveGuard, useView } from "./Workspace";
import { useWindow } from "./window";
import type { Host } from "./hosts";

const destinations = ["Tasks", "Inbox", "Queue", "Automations"] as const;
type Destination = typeof destinations[number];
export type TaskTab = "Overview" | "Team" | "Details" | "Chat" | "Run" | "Changes" | "Results";
export type Detail =
	| { kind: "automation"; view?: "context" | "versions"; check?: { sequence: number; checkedAt: string }; automationId: string; projectId: string; createdAt: string;
		run?: { id: string; scheduledFor: string; sessionId?: string; revision?: number | null } }
	| { kind: "task"; instance: string; agent: string; tab: TaskTab; orchestrator?: true; version?: string;
		evidence?: string; gateRevision?: number; result?: { id: string; revision: number }; pr?: { url: string; number: number; checks: boolean; files?: boolean };
		journal?: "Activity" | "Agents";
		request?: { kind: "user_input" | "approval"; key: string };
		sessionId: string; reviewer?: string; agentInstance?: string; conversationId?: string; turnId?: string; messageId?: string; runId?: string; stepId?: string }
	| { kind: "item"; item: string; revision: string; createdAt?: string; edit?: boolean; fromCreation?: boolean }
	| { kind: "newChat" }
	| { kind: "brief"; lane?: string; origin?: string }
	| { kind: "settings"; page: string };
export type Route = { page: Destination; sourceMenu?: boolean; sourceAnchor?: string; sourceCreated?: string; detail?: Detail;
	automation?: Extract<Detail, { kind: "automation" }>; compare?: boolean; reply?: boolean };
export interface Navigation {
	route: Route;
	listVisible: boolean;
	divided?: boolean;
	fileBack?: React.RefObject<(() => void) | null>;
	automation?: Extract<Detail, { kind: "automation" }>;
	foldedReply?: boolean;
	deleted?: boolean;
	select: (detail: Detail, row: HTMLElement) => void;
	open: (detail: Detail, source?: HTMLElement, runProject?: string) => void;
	replace: (detail: Detail) => void;
	compare: () => void;
	back: () => boolean;
	consumeReturn: (anchor: string) => boolean;
	removed: (item: DeletedItem) => void;
	confirmed: (message: string) => void;
	resumed: (target: Extract<Detail, { kind: "task" }>) => void;
	finished: (instance: string, archived: boolean) => void;
}
interface Screen {
	list: (navigation: Navigation) => ReactNode;
	detail?: (detail: Detail, navigation: Navigation) => ReactNode;
	beside?: (detail: Detail, navigation: Navigation) => ReactNode;
}

const icons = { Inbox, Tasks: ListChecks, Queue: ListOrdered, Automations: Zap };

// V1 checkpoints can include both of the old overlapping task views.
// Preserve pins, the selected recipient and the original return row.
export function restoreRoutes(stored: Route[]) {
	const routes: Route[] = [];
	for (const route of stored) {
		const d = route.detail;
		if (d?.kind === "settings" && d.page === "usage") continue;
		const detail = d?.kind === "task" && String(d.tab) === "Summary" ? { ...d, tab: "Details" as const } :
			d?.kind === "settings" && d.page === "appearance" ? { ...d, page: "preferences" } : d;
		const last = routes.at(-1);
		if (detail && last?.detail && sameDrawerTarget(last.detail, detail) &&
			last.compare === route.compare && last.reply === route.reply) continue;
		routes.push(detail === d ? route : { ...route, detail });
	}
	if (!routes.length && stored.length) routes.push({ page: "Tasks" });
	return routes;
}

// The task header can issue commands while a companion or file reader
// covers the originating component. Keep feedback outside both readers.
const FeedbackTarget = createContext<HTMLDivElement | null>(null);
export function TaskFeedback({ children }: { children: ReactNode }) {
	const target = useContext(FeedbackTarget);
	return target ? createPortal(children, target) : children;
}

export const Companion = createContext<{
	pane: HTMLDivElement | null; show: (close?: () => () => void, image?: boolean) => void;
	split: boolean;
	reply: (active: boolean) => void;
	reveal?: () => void;
} | undefined>(undefined);

// Drawer destinations and the resolved project lead use scalar fields.
// Compare both sets of keys so evidence pins stay distinct.
function sameDrawerTarget(current: Record<string, unknown> | undefined, target: Record<string, unknown>) {
	return !!current && Object.keys({ ...current, ...target }).every(key => current[key] === target[key]);
}

export function Shell({ tools, chooser, host, client, project, screens, switchContext, needsAttention, onExit, banner, attentionCount, otherCount, incomplete, checkingInbox, partial }: {
	chooser?: { content: ReactNode; close: () => void; searching: boolean; search: (open: boolean) => void };
	client?: PairedClient; tools?: (nav: Navigation, current?: string) => ReactNode; host: Host; project: { id: string; label: string }; screens: Partial<Record<Destination, Screen>>;
	attentionCount?: number; otherCount?: number; incomplete?: boolean; checkingInbox?: boolean; partial?: boolean;
	switchContext?: () => void; needsAttention?: boolean; onExit?: () => boolean; banner?: ReactNode;
}) {
	const scope = { project: project.id };
	const available = destinations.filter(page => screens[page]);
	// A foreground refresh can change attention counts without navigating.
	const [home] = useState<Destination>(() => needsAttention && screens.Inbox ? "Inbox" : screens.Tasks ? "Tasks" : available[0]);
	const [stored, save, currentHistory] = useView<Route[]>(scope, "history", [{ page: home }]);
	// The old More landing becomes the project root. Preserve any pinned
	// detail stack above it and explicit Show/Hide list preferences.
	const history = restoreRoutes(stored).map(entry => screens[entry.page] ? entry : { ...entry, page: home });
	const [collapsed, collapse] = useView(scope, "collapsed", true);
	const route = history.at(-1) ?? { page: home };
	const screen = screens[route.page] ?? screens[home]!;
	const detail = route.detail;
	const linkedQueue = detail?.kind === "settings" && detail.page === "queue";
	const [searchOpen, search] = useView({ ...scope, form: linkedQueue ? "Queue" : route.page }, "searching", false);
	const [, showActivity] = useView({ ...scope, form: "inbox" }, "activity", false);
	const [lane, focusLane] = useQueueFocus(project.id);
	const searching = (!detail || linkedQueue) && searchOpen;
	const editor = detail?.kind === "brief";
	const compare = !!(route.compare && screen.beside);
	const size = useWindow();
	const [editing, setEditing] = useView(scope, "editing", false);
	const trigger = useRef<HTMLElement | null>(null);
	const fileBack = useRef<(() => void) | null>(null);
	const [pane, setPane] = useState<HTMLDivElement | null>(null);
	const [feedbackTarget, setFeedbackTarget] = useState<HTMLDivElement | null>(null);
	const [preview, showPreview] = useState<() => void>();
	const [image, showImage] = useState(false);
	// Run and file readers register with this callback in a layout effect.
	const show = useCallback((close?: () => () => void, media = false) => {
		showPreview(close);
		showImage(media);
	}, []);
	// Keep both snapshots mounted offline. On recreation the saved route
	// must enable the portal before its child can register a preview.
	const compactReply = !size.split && route.reply;
	const backToEvidence = !!compactReply && !!preview;
	// In Chat the file is the companion. Only a companion reply uses the lead header.
	const primaryChat = detail?.kind === "task" && detail.tab === "Chat";
	const foldedReply = backToEvidence && !primaryChat;
	const reader = detail?.kind === "task" && (detail.tab === "Changes" || detail.tab === "Results");
	const canList = !!detail && !editor && detail.kind !== "newChat" && detail.kind !== "settings" && !compare && !preview && size.split;
	const dual = !chooser && !!detail && (compare || !!preview || canList && !collapsed) && size.split;
	const before = history.slice(0, -1);
	// A linked session stays above its automation in the caller's stack.
	// Drawer tools always belong to the drawer project.
	const automation = detail?.kind === "automation" ? detail : route.automation;
	const owner = automation?.projectId ?? project.id;
	// The source stays in saved history for focus restoration. Only a live
	// Back can ask a late-loading disclosure to reveal its opener once.
	const pendingReturn = useRef<Route | undefined>(undefined);
	const content = useRef<HTMLDivElement>(null);
	function setReply(reply: boolean) {
		if (reply === !!route.reply || currentHistory() !== stored) return;
		save([...before, { ...route, reply }]);
	}
	const guard = useLeaveGuard();
	function leave(action: () => void, switching = false) {
		if ((detail || switching) && guard) guard(action);
		else action();
	}
	function back() {
		if (chooser) {
			if (chooser.searching) chooser.search(false);
			else chooser.close();
			return true;
		}
		if (searching) { search(false); return true; }
		if (lane && (linkedQueue || !detail && route.page === "Queue")) { focusLane(); return true; }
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
		if (fileBack.current) { fileBack.current(); return true; }
		if (compare) { setEditing(false); save([...before, { ...route, compare: false }]); }
		else if (before.length) {
			pendingReturn.current = before.at(-1);
			save(before);
		} else return onExit?.() ?? false;
		return true;
	}
	useBack(back);
	const [notice, announce] = useState<{
		message: string; page: Destination; detail?: Detail; handle: string; project: string;
	}>();
	function confirm(message: string, owner: Route) {
		announce({ message, detail: owner.detail, page: owner.page, handle: host.handle, project: project.id });
	}
	const visible = notice && !chooser && notice.handle === host.handle && notice.project === project.id &&
		notice.page === route.page && notice.detail === detail;
	// A fresh read on the replacement connection may confirm a saved finish.
	// Clear only feedback that predates the change.
	useLayoutEffect(() => announce(undefined), [client, client?.continuity]);
	const { notice: receipt, showDeletion } = useQueueNotice(chooser ? undefined : route, lane);
	// A confirmed deletion still returns focus to its neighbour after a stream gap.
	const [deletionReturn, setDeletionReturn] = useState<Route>();
	const deleted = route === deletionReturn;
	useLayoutEffect(() => {
		if (deletionReturn && !deleted) setDeletionReturn(undefined);
	}, [deletionReturn, deleted]);
	useLayoutEffect(() => {
		if (!notice) return;
		if (!visible) { announce(undefined); return; }
		const timer = setTimeout(() => announce(undefined), 5000);
		return () => clearTimeout(timer);
	}, [notice, visible]);
	const showList = !detail || (dual && !compare && !preview);
	const navigation: Navigation = {
		listVisible: showList && !chooser,
		divided: dual, fileBack,
		automation,
		deleted,
		removed: item => {
			if (detail?.kind !== "item" || owner !== item.projectId ||
				detail.item !== item.id || (detail.createdAt ? detail.createdAt !== item.createdAt :
					detail.revision && detail.revision !== String(item.revision))) return;
			const now = currentHistory();
			if (now.at(-1)?.detail !== detail) {
				// A related item may now be on top. Only remove our exact opener
				// from its Back stack, leaving the new selection untouched.
				if (now.some(entry => entry.detail === detail))
					save(now.filter(entry => entry.detail !== detail));
				return;
			}
			// A linked proposal belongs to the run’s destination, which can
			// differ from the drawer project (including General Chat).
			const parent = now.at(-2);
			if (route.automation && parent?.detail?.kind === "automation" && parent.detail.run) {
				setEditing(false);
				trigger.current = null;
				const destination = { ...parent, sourceAnchor: undefined, sourceCreated: undefined };
				save([...now.slice(0, -2), destination]);
				confirm("Work item deleted", destination);
				return;
			}
			// Retain task and Inbox origins. Drop the deleted instance and any
			// previous queue list underneath it, including the stale row anchor.
			const remaining = restoreRoutes(now).slice(0, -1).filter(({ detail: prior }) => prior?.kind !== "item" ||
				prior.item !== item.id || prior.createdAt && prior.createdAt !== item.createdAt);
			const last = remaining.at(-1);
			if (last?.page === "Queue" && !last.detail || last?.detail?.kind === "settings" && last.detail.page === "queue") remaining.pop();
			trigger.current = null;
			setEditing(false);
			const destination: Route = { page: "Queue" };
			announce(undefined);
			setDeletionReturn(destination);
			showDeletion(destination, item);
			save([...remaining, destination]);
		},
		confirmed: message => {
			if (!client?.signal.aborted && detail && currentHistory().at(-1)?.detail === detail) confirm(message, route);
		},
		resumed: target => {
			if (detail?.kind !== "task" || detail.instance !== target.instance || currentHistory() !== stored) return;
			const open = target.tab === "Chat" && (detail.tab !== "Chat" || hasChatPin(detail));
			if (open) navigation.open(target);
			confirm("Agent resumed", open ? { ...route, detail: target } : route);
		},
		finished: (instance, archived) => {
			if (detail?.kind !== "task" || detail.instance !== instance || currentHistory() !== stored) return;
			if (archived) {
				// Drop all tabs and agent links for this task, preserving its source.
				const remaining = before.filter(r => r.detail?.kind !== "task" || r.detail.instance !== instance);
				setEditing(false);
				const destination = remaining.at(-1) ?? { page: route.page };
				save(remaining.length ? remaining : [destination]);
				confirm((owner ? "Task" : "Chat") + " archived", destination);
			} else confirm((owner ? "Task" : "Chat") + " marked complete", route);
		},
		consumeReturn: anchor => {
			if (pendingReturn.current !== route || route.sourceAnchor !== anchor) return false;
			pendingReturn.current = undefined;
			return true;
		},
		route, back: pop, foldedReply: foldedReply || !!(compare && !size.split && editing),
		// A master-list selection starts a new detail stack, even when the
		// other pane is several levels deep in a previous task.
		select: (next, row) => {
			trigger.current = row;
			setEditing(false);
			save([{ page: route.page, sourceAnchor: row.dataset.anchor, sourceCreated: row.dataset.created }, { page: route.page, detail: next }]);
		},
		open: (next, source, runProject) => {
			if (!detail && document.activeElement instanceof HTMLElement) trigger.current = document.activeElement;
			// Only the current navigation owns a detail opener. The original
			// queue selection stays on its separate history entry.
			const parent = { ...route, sourceMenu: source?.matches('[aria-label="Menu"]') || undefined,
				sourceAnchor: source?.dataset.anchor, sourceCreated: source?.dataset.created };
			// A past run can belong to a different workspace than the schedule now does.
			const origin = automation && runProject !== undefined && (next.kind === "task" || next.kind === "item") ? { ...automation, projectId: runProject } : automation;
			save([...before, parent, { page: route.page, detail: next, automation: parent.sourceMenu ? undefined : origin }]);
		},
		replace: next => {
			const parent = before.at(-1);
			if (detail?.kind === "settings" && detail.page === "orchestrator" &&
				sameDrawerTarget(parent?.detail, next)) {
				save(before);
				return;
			}
			if (next.kind === "task" && next.tab === "Chat") {
				// Collapse child conversations on return to the lead. Keep a
				// different prior pin behind the selected conversation for Back.
				for (let i = before.length - 1; i >= 0; i--) {
					const prior = before[i].detail;
					if (prior?.kind !== "task" || prior.tab !== "Chat" || prior.instance !== next.instance) break;
					if (prior.agent === next.agent && prior.agentInstance === next.agentInstance && prior.reviewer === next.reviewer) {
						setEditing(false);
						const keepPin = hasChatPin(prior) && (prior.messageId !== next.messageId ||
							prior.turnId !== next.turnId || prior.conversationId !== next.conversationId);
						save([...before.slice(0, keepPin ? i + 1 : i), { ...before[i], detail: next }]);
						return;
					}
					if (next.agent !== next.sessionId || prior.agent === prior.sessionId) break;
				}
			}
			save([...before, { page: route.page, detail: next, automation: route.automation,
				compare: next.kind === "task" && next.tab !== "Chat" && compare }]);
		},
		compare: () => save([...before, { ...route, compare: !compare }]),
	};
	const showSide = foldedReply || !!preview && (dual || primaryChat && !compactReply) || compare && (dual || editing);
	const showDetail = !!detail && (!showSide || dual);
	const feedback = detail?.kind === "task" && <div className="task-feedback" ref={setFeedbackTarget} />;
	const previous = useRef(route);
	// A split-view list can remain mounted through a navigation.
	useLayoutEffect(() => {
		window.dispatchEvent(new Event("ao-navigate"));
	}, [route.page, detail, compare, searching, !!chooser, !!preview]);
	const choosing = useRef(false);
	useLayoutEffect(() => {
		if (chooser && !chooser.searching || !chooser && choosing.current) {
			const target = chooser ? ".catalog .reading" : "header [aria-label=Menu]";
			content.current?.closest(".frame")?.querySelector<HTMLElement>(target)?.focus({ preventScroll: true });
		}
		choosing.current = !!chooser;
	}, [!!chooser]);
	useLayoutEffect(() => {
		if (previous.current === route) return;
		const prior = previous.current.detail;
		const changed = previous.current.page !== route.page || prior?.kind !== detail?.kind ||
			(prior?.kind === "task" && detail?.kind === "task" &&
				(prior.instance !== detail.instance || prior.agent !== detail.agent || prior.reviewer !== detail.reviewer ||
					(detail.tab === "Details" || detail.tab === "Team") && prior.tab !== detail.tab && !!route.sourceAnchor)) ||
			(prior?.kind === "item" && detail?.kind === "item" && prior.item !== detail.item) ||
			(prior?.kind === "automation" && detail?.kind === "automation" && !sameDrawerTarget(prior, detail)) ||
			(prior?.kind === "settings" && detail?.kind === "settings" && !sameDrawerTarget(prior, detail)) ||
			previous.current.compare !== route.compare;
		previous.current = route;
		if (!changed || detail?.kind === "newChat") return;
		const pane = content.current?.querySelector<HTMLElement>(showDetail && detail ? ".primary" : ".master");
		const opener = route.sourceMenu ? content.current?.closest(".frame")?.querySelector<HTMLElement>("header [aria-label=Menu]") :
			!detail && trigger.current?.isConnected && trigger.current !== document.body ? trigger.current : undefined;
		if (!detail) trigger.current = null;
		// Archiving removes the opener. Keep the restored search field's focus.
		if (!detail && searching && visible) return;
		// After recreation the list can arrive after Back. Only transfer focus
		// while it remains on the pane, and only to the original instance.
		const source = () => pane && Array.from(pane.querySelectorAll<HTMLElement>("button[data-anchor]"))
			.find(row => row.dataset.anchor === route.sourceAnchor && (!route.sourceCreated || row.dataset.created === route.sourceCreated));
		const row = opener ?? (route.sourceAnchor ? source() : undefined);
		(row ?? pane)?.focus({ preventScroll: true });
		if (row || !route.sourceAnchor || !pane) return;
		const observer = new MutationObserver(() => {
			const target = source();
			if (target && document.activeElement === pane) target.focus({ preventScroll: true });
		});
		const stop = () => observer.disconnect();
		observer.observe(pane, { childList: true, subtree: true });
		pane.addEventListener("blur", stop, { once: true });
		return () => { stop(); pane.removeEventListener("blur", stop); };
	}, [route, detail, showDetail]);

	const suffix = (partial ? "+" : "") + (incomplete ? "?" : "");
	const count = attentionCount === undefined || incomplete && !attentionCount ? "count unavailable" :
		attentionCount + suffix + " open in " + project.label + (incomplete ? ", count unconfirmed" : "");
	const announcement = otherCount && attentionCount === 0 && !incomplete && !partial ? otherCount + " open in other projects" :
		count + (otherCount ? ", " + otherCount + suffix + " in other projects" : "");
	// A reconnect temporarily makes the badge unconfirmed. Repeating the
	// same count after the new feed settles would interrupt the reader twice.
	const [spoken, speak] = useState("");
	useLayoutEffect(() => { if (!incomplete) speak(announcement); }, [announcement, incomplete]);
	const unknown = checkingInbox ? "" : "?";
	const badge = incomplete || attentionCount === undefined ? unknown : partial ? Math.min(99, attentionCount) + "+" : attentionCount || (otherCount ? "•" : "");
	const shortBadge = typeof badge === "number" && badge > 99 ? "99+" : badge;
	const backLabel = backToEvidence || showSide && !dual ? "Back to evidence" : editor ? "Close" :
		route.page === "Queue" && detail?.kind === "item" && !before.at(-1)?.detail ? "Back to lanes" : "Back";
	const tool = detail?.kind === "settings" ? detail.page :
		detail?.kind === "task" && detail.orchestrator ? "orchestrator" : undefined;
	const pageName = (page: Destination) => page === "Tasks" && !project.id ? "General Chat" : page;
	const drawer = <>
		<button className="ghost switch" disabled={!switchContext} onClick={() => switchContext && leave(switchContext, true)}
			aria-current={chooser ? "page" : undefined}
			aria-label={["Switch project or host", project.label, host.label, connection(host), "Projects & hosts"].join(" · ")}>
			<img alt="" width="36" height="36" src={logo} />
			<span><strong>{project.label}</strong><small>{host.label}{host.status !== "ONLINE" && " · " + connection(host)}</small></span>
			<ChevronsUpDown />
		</button>
		<nav aria-label="Main">{available.map(page => {
			const Icon = icons[page];
			const name = pageName(page);
			return <button key={page} className="ghost" aria-label={page === "Inbox" ? "Inbox · " + announcement : name}
				aria-current={!chooser && !tool && route.page === page ? "page" : undefined}
				onClick={() => leave(() => {
					chooser?.close();
					trigger.current = null;
					if (page === "Inbox") showActivity(false);
					save([{ page }]);
				})}>
				<Icon />{name === "Queue" ? "Work queue" : name}{page === "Inbox" && !!badge && <small className="attention">{badge}</small>}
				{!chooser && !tool && route.page === page && <Check className="selected-mark" />}
			</button>;
		})}</nav>
		{otherCount ? <small>{otherCount}{suffix} open in other projects</small> : null}
		{tools?.({ ...navigation, open: next => {
			chooser?.close();
			if (sameDrawerTarget(detail, next)) return;
			const menu = content.current?.closest(".frame")?.querySelector<HTMLElement>("header [aria-label=Menu]");
			leave(() => navigation.open(next, menu ?? undefined));
		} }, chooser ? undefined : tool)}
	</>;
	return <Frame success={visible ? notice.message : undefined} dismissPanels={deleted} host={host} project={project.label} dual={dual} drawer={drawer} editor={editor} preview={!chooser && primaryChat && image && showSide}
		hideMore={!!chooser || !detail && route.page !== "Queue"}
		searching={chooser?.searching ?? searching} search={chooser?.search ?? search} count={"Inbox · " + announcement}
		badge={shortBadge ? <b aria-hidden="true">{shortBadge}</b> : null}
		back={chooser ? { label: "Back", run: back } : detail && { label: backLabel, run: back }}
		more={!chooser && canList && <button className="ghost" onClick={() => collapse(!collapsed)}>
			<PanelLeft />{collapsed ? "Show list" : "Hide list"}</button>}>
		<div className="workspace">
			{receipt && <div className="queue-notice-area" style={dual && !size.horizontal ? size.safe : undefined}>
				<div className="queue-notice" role="status"><CircleCheck aria-hidden />{receipt.message}</div>
			</div>}
			<span className="sr-only" aria-live="polite" aria-atomic="true">{visible && notice.message}</span>
			<span className="inbox-announce" aria-live="polite" aria-atomic="true">{spoken}</span>
			{/* Keep the split grid aligned with the physical hinge. */}
			{!dual && banner}
			{chooser?.content}
			<div ref={content} hidden={!!chooser} className={"panes" + (primaryChat && image ? " with-preview" : "") + (dual ? " dual" : "") + (size.horizontal ? " vertical" : "")}
				style={dual ? size.grid : undefined}
				onFocusCapture={event => {
					if (size.split && content.current?.contains(event.target)) {
						setReply(event.target.matches(".companion .chat :is(textarea,input)") ||
							primaryChat && !!preview && event.target.matches(".primary .chat :is(textarea,input)"));
					}
				}}
				onBlurCapture={event => { if (size.split && event.relatedTarget && content.current?.contains(event.relatedTarget)) setReply(false); }}>
				<div className="pane master" hidden={!showList} tabIndex={-1} role="region" aria-label={pageName(route.page)}>
					<HeaderScope active={!detail && !chooser}>{screen.list(navigation)}</HeaderScope>
				</div>
				<div ref={setPane} className="pane companion" hidden={!showSide} role="region" aria-label="Alongside"
					onFocusCapture={event => { if (dual) setEditing(event.target.matches("textarea,input")); }}
					onBlurCapture={event => { if (dual && event.relatedTarget) setEditing(false); }}>
					{!showDetail && feedback}
					{compare && detail && screen.beside?.(detail, navigation)}
				</div>
				<div className="pane primary" hidden={!showDetail} tabIndex={-1} role="region" aria-label="Detail">
					{dual && banner}
					{showDetail && feedback}
					{detail && !(chooser && detail.kind === "newChat") && <HeaderScope active={!chooser}><Companion.Provider value={size.split || compactReply || primaryChat || reader ? {
						pane, split: size.split, reply: setReply, show,
						reveal: compactReply && primaryChat ? () => setReply(false) : undefined,
					} : undefined}>
						<FeedbackTarget.Provider value={feedbackTarget}>
							{screen.detail?.(detail, navigation)}
						</FeedbackTarget.Provider>
					</Companion.Provider></HeaderScope>}
				</div>
			</div>
		</div>
	</Frame>;
}
