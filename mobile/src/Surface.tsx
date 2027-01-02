import { createPortal } from "react-dom";
import { createContext, useContext, useId, useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode, type RefObject } from "react";
import { ArrowLeft } from "lucide-react";
import { XIcon } from "../../packages/product-ui/src/icons";
import { useLeaveGuard } from "./Workspace";
import { DownloadDialog } from "./Download";
import { HeaderProgress, useDelayedNotice } from "./Status";
import { useWindow } from "./window";

// Native Back and hardware Escape share one path. Modal dialogs own the
// first step, including confirmation nested inside an editor.
export function useBack(back: () => boolean, enabled = true) {
	useLayoutEffect(() => {
		if (!enabled) return;
		window.aoBack = () => {
			const dialog = Array.from(document.querySelectorAll("dialog[open]")).at(-1);
			// A slash picker belongs to the foreground composer, including
			// the one inside Write reply. Dismiss it before its owner.
			const picker = (dialog ?? document).querySelector(".slash-picker");
			if (picker && !picker.dispatchEvent(new Event("cancel", { cancelable: true }))) return true;
			if (!dialog) return back();
			dialog.dispatchEvent(new Event("cancel", { cancelable: true }));
			return true;
		};
		function escape(event: KeyboardEvent) {
			if (event.key === "Escape" && !event.defaultPrevented && window.aoBack?.()) event.preventDefault();
		}
		window.addEventListener("keydown", escape);
		return () => { delete window.aoBack; window.removeEventListener("keydown", escape); };
	});
}

// Reuse the app's event root. Registering a second event boundary on body
// can hide the Chat controls from Android WebView accessibility.
export function sheetPortal(children: ReactNode) {
	return createPortal(children, document.getElementById("root") ?? document.body);
}

// Either Chat pane may be hidden while its modal owns focus. Only the
// companion needs a callback to keep its conversation mounted.
export const PortalSheets = createContext<{ present?: () => () => void } | undefined>(undefined);

interface SheetProps {
	closeLabel?: string;
	closeIcon?: ReactNode;
	back?: boolean;
	descriptionId?: string;
	icon?: ReactNode;
	title: string;
	subtitle?: ReactNode;
	progress?: string;
	returnAnchor?: string;
	returnFocus?: HTMLElement;
	tools?: ReactNode;
	children: ReactNode;
	actions?: ReactNode;
	close: () => void;
	dirty?: boolean;
	discard?: () => void;
	small?: boolean;
	panel?: "reply-reader" | "drawer" | "options" | "editor" | "work-review" | "queued-messages" | "media" | "image" | "files" | "markdown";
	titlePane?: CSSProperties;
	headerRef?: RefObject<HTMLDivElement | null>;
	anchorBar?: RefObject<HTMLElement | null>;
	pending?: boolean;
	dismissDisabled?: boolean;
	done?: boolean;
	guardEdits?: boolean;
}

function panelFocus(dialog: HTMLDialogElement) {
	// Close precedes the commands in tab order. Keep focus there for a
	// selection title or an unavailable or destructive first command.
	const first = dialog.querySelector<HTMLElement>(".panel-list :is(button, strong)");
	return first?.matches("button:enabled:not(.danger)") ? first : dialog.querySelector("button");
}

export function Sheet({ title, closeLabel, closeIcon, back, descriptionId, icon, subtitle, progress, returnAnchor, returnFocus, tools, children, actions, close,
	dirty, discard, small, panel, titlePane, headerRef, anchorBar, pending = false, dismissDisabled, done, guardEdits }: SheetProps) {
	const portal = useContext(PortalSheets);
	const ref = useRef<HTMLDialogElement>(null);
	const titleId = useId();
	const busy = useDelayedNotice(progress);
	const caption = busy ? <HeaderProgress label={busy} /> : subtitle;
	const described = panel === "editor" || !!busy;
	const navigation = panel === "drawer" || panel === "options" || panel === "files";
	const downloadDialog = useContext(DownloadDialog);
	const fileReader = !!headerRef || panel === "markdown" || panel === "image";
	const downloadTarget = fileReader || panel === "editor" || panel === "work-review" || panel === "queued-messages";
	const header = !navigation && panel !== "markdown";
	const [confirm, setConfirm] = useState(false);
	const { safe, drawerSafe } = useWindow();
	const guard = useLeaveGuard();
	function dismiss() {
		if (dismissDisabled) return;
		if (dirty) setConfirm(true);
		else if (guard && guardEdits) guard(close);
		else close();
	}
	useLayoutEffect(() => {
		// Header portals populate their target on the second layout pass.
		if (pending) return;
		const dialog = ref.current!;
		// A restored sheet has no focused opener. Only look in its invoking
		// surface, since the same file can appear in several nested sheets.
		const opener = returnAnchor && Array.from(dialog.parentElement!.querySelectorAll<HTMLElement>("[data-anchor]"))
			.find(row => row.dataset.anchor === returnAnchor)?.querySelector("button");
		const previous = opener || returnFocus || document.activeElement;
		const focused = navigation ? panelFocus(dialog) :
			dialog.querySelector<HTMLElement>("[data-restore-focus]") ?? dialog.querySelector<HTMLElement>("h2");
		const release = portal?.present?.();
		window.dispatchEvent(new Event("ao-navigate"));
		dialog.showModal();
		// Keep download controls in the active modal, including when a reader
		// opens over a queue and then returns to it.
		if (downloadTarget) downloadDialog?.(dialog);
		focused?.focus({ preventScroll: true });
		return () => {
			// Nested dialogs are removed outside-in. Release the inner modal
			// first so the original opener is no longer inert when focused.
			for (const nested of dialog.querySelectorAll<HTMLDialogElement>("dialog[open]")) nested.close();
			dialog.close();
			if (downloadTarget) downloadDialog?.(Array.from(document.querySelectorAll<HTMLDialogElement>("dialog[open][data-download-target]")).at(-1) ?? null);
			release?.();
			if (previous instanceof HTMLElement && previous.isConnected) {
				previous.focus({ preventScroll: true });
				if (opener) opener.scrollIntoView?.({ block: "nearest" });
			}
		};
	}, [pending]);
	useLayoutEffect(() => {
		// Reveal the focused row once the header portal is ready and after pane changes.
		if (titlePane && !pending) ref.current?.querySelector<HTMLElement>(":focus")?.scrollIntoView?.({ block: "nearest" });
	}, [pending, titlePane]);
	useLayoutEffect(() => {
		const target = anchorBar?.current;
		if (!target) return;
		const dialog = ref.current!;
		const position = () => {
			const bar = target.getBoundingClientRect();
			const box = dialog.getBoundingClientRect();
			dialog.style.setProperty("--menu-top", Math.min(bar.bottom - box.top - 2, box.height / 3) + "px");
			// An asymmetric hinge can put the bar wholly outside the safe dialog.
			const right = bar.right <= box.left ? 8 : Math.max(8, box.right - bar.right + 8);
			dialog.style.setProperty("--menu-right", right + "px");
		};
		position();
		const observer = typeof ResizeObserver === "function" ? new ResizeObserver(position) : undefined;
		observer?.observe(target);
		observer?.observe(dialog);
		return () => observer?.disconnect();
	}, [anchorBar, safe]);
	const leading = back || panel === "editor" || panel === "media" || panel === "reply-reader";
	const exit = <button className="ghost" aria-label={closeLabel ?? (panel === "reply-reader" ? "Return to conversation" : done ? "Done" : "Close " + title)}
		disabled={dismissDisabled} onClick={dismiss}>
		{back || panel === "reply-reader" ? <ArrowLeft /> : done ? "Done" : closeIcon ?? <XIcon />}
	</button>;
	const dialog = <dialog ref={ref} data-download-target={downloadTarget || undefined} data-file-reader={fileReader || undefined} data-title-menu={titlePane && ""}
		style={titlePane ?? (panel === "drawer" ? drawerSafe : safe)} aria-label={header ? undefined : title}
		aria-labelledby={header ? titleId : undefined} aria-describedby={descriptionId ?? (described && caption ? titleId + "-state" : undefined)}
		aria-modal="true" className={"sheet" + (small ? " small" : panel === "image" ? " media image" : panel ? " " + panel : "") + (anchorBar ? " anchored" : "")}
		onKeyDown={event => {
			if (panel !== "drawer" || event.key !== "Tab") return;
			const buttons = event.currentTarget.querySelectorAll<HTMLButtonElement>("button:enabled");
			const first = buttons[0], last = buttons[buttons.length - 1];
			if (event.target !== (event.shiftKey ? first : last)) return;
			event.preventDefault();
			(event.shiftKey ? last : first).focus();
		}}
		onClick={event => { if (event.target === event.currentTarget) dismiss(); }}
		onCancel={e => { e.preventDefault(); e.stopPropagation(); dismiss(); }}>
		<div className="sheet-content">
			{header && <div ref={headerRef} className={"bar" + (subtitle ? " file-heading" : "") + (back ? " back-heading" : "")}>
				{leading && exit}
				<h2 tabIndex={-1} id={titleId} aria-label={described ? title : undefined}>{icon}{caption ? <><bdi>{title}</bdi><small id={titleId + "-state"}>{caption}</small></> : title}</h2>
				{tools}
				{(!icon || closeLabel) && !leading && exit}
			</div>}
			<div className="sheet-body">{navigation && panel !== "files" && exit}{children}</div>
			{actions && <div className="actions">{actions}</div>}
			{confirm && <Confirmation title="Discard changes?" cancelLabel="Keep editing" cancel={() => setConfirm(false)}
				confirmLabel="Discard" confirm={() => { discard?.(); close(); }}>Unsent edits will be lost.</Confirmation>}
		</div>
	</dialog>;
	return portal || panel === "media" || panel === "image" ? sheetPortal(<PortalSheets.Provider value={undefined}>{dialog}</PortalSheets.Provider>) : dialog;
}

export function Confirmation({ title, cancelLabel = "Cancel", cancel, confirmLabel, confirm, disabled, children }: {
	title: string; cancelLabel?: string; cancel: () => void; confirmLabel: string; confirm: () => void; disabled?: boolean; children: ReactNode;
}) {
	return <Sheet title={title} close={cancel} small actions={<>
		<button className="secondary" onClick={cancel}>{cancelLabel}</button>
		<button disabled={disabled} onClick={confirm}>{confirmLabel}</button>
	</>}><p>{children}</p></Sheet>;
}

export function Feedback({ state, children }: {
	state: "loading" | "empty" | "stale" | "error" | "success"; children: ReactNode;
}) {
	return <p className={"feedback " + state} role={state === "error" ? "alert" : "status"}>{children}</p>;
}
