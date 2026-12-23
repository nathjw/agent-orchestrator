import type { ReactNode } from "react";
import { useEffect, useRef, useState } from "react";
import { Dialog } from "radix-ui";
import { createPortal } from "react-dom";
import { BackNavigationDialogScope, useBackNavigation } from "../lib/back-navigation";
import type { AppIcon } from "./icons";
import { useRestoreFocusOnClose } from "../hooks/useRestoreFocusOnClose";
import { SwipeNavigation, type SwipeNavigationActions } from "./SwipeNavigation";
import { cn } from "../lib/utils";
import { labelForHost } from "../lib/host-clients";
import {
	DialogHeader,
	settingsDialogBodyClass,
	settingsDialogHeaderClass,
	settingsDialogSurfaceClass,
} from "./ui/dialog";
import { NAV_ROW_HIGHLIGHT_HOST_CLASS, NavRowHighlight } from "./NavRowHighlight";
import { CloseButton } from "./ui/close-button";
import { Pressable } from "./ui/pressable";

export type ProjectSettingsDialogLayer = {
	title: string;
	remoteHostId?: string;
	remoteHostLabel?: string;
	bodyKey?: string;
	cueBusy: boolean;
	isBodyReady: boolean;
	close: () => void;
	body: () => ReactNode;
	navigation: SwipeNavigationActions;
	navItems: Array<{
		id: string;
		label: string;
		icon: AppIcon;
		active: boolean;
		disabled?: boolean;
		onSelect: () => void;
	}>;
};

/** Host and project settings share the responsive layout. Desktop settings use the compact variant. */
export function ProjectSettingsDialog({
	layer,
	covered = false,
	footer,
	saving = false,
	compact = false,
	navLabel,
	description,
}: {
	layer: ProjectSettingsDialogLayer;
	covered?: boolean;
	footer?: ReactNode;
	saving?: boolean;
	compact?: boolean;
	navLabel?: string;
	description?: string;
}) {
	useBackNavigation(!covered, () => { if (!layer.cueBusy) layer.close(); }, 100);
	const wrapNavigation = !compact && layer.navItems.length > 3;
	const contentRef = useRef<HTMLDivElement>(null);
	const restoreFocusOnClose = useRestoreFocusOnClose(!covered);
	// The body renders into a detached host so it stays mounted (and keeps its draft)
	// while recovery settings cover the dialog, then is re-attached when it returns.
	const [bodyHost] = useState(() => document.createElement("div"));
	useEffect(() => {
		bodyHost.className = "flex min-h-0 flex-1 flex-col";
	}, [bodyHost]);
	// That portal puts the body outside the Dialog's React tree, so Radix cannot
	// tell that a popover, menu, or picker a page opens (portalled to <body>)
	// belongs to the dialog: a press in one reads as outside and would dismiss
	// the dialog, dropping the pick. React still routes events through portals
	// along the React tree, so remember each press that starts anywhere in the
	// body's tree (the page or anything it portals) and keep the dialog open
	// for exactly that press. A press on the backdrop never passes through here.
	const bodyPointerDown = useRef<Event | null>(null);
	return (
		<BackNavigationDialogScope>
			{createPortal(
				<div
					className="contents"
					onPointerDownCapture={(event) => {
						bodyPointerDown.current = event.nativeEvent;
					}}
				>
					{layer.body()}
				</div>,
				bodyHost,
			)}
			<Dialog.Root
				open={!covered}
				onOpenChange={(open) => {
					if (!open) layer.close();
				}}
			>
				<Dialog.Portal>
					<Dialog.Overlay
						className="dialog-overlay z-[calc(var(--z-overlay)-1)] animate-overlay-in motion-reduce:animate-none"
						data-testid="settings-dialog-overlay"
						onWheel={(event) => event.preventDefault()}
					/>
					<Dialog.Content
						aria-modal="true"
						className={cn(
							settingsDialogSurfaceClass,
							"fixed left-1/2 top-1/2 z-overlay w-(--size-settings-dialog-wide) -translate-x-1/2 -translate-y-1/2 origin-center overflow-hidden p-0 animate-modal-in motion-reduce:animate-none sm:rounded-lg",
							compact
								? "min-h-[min(32rem,var(--size-settings-dialog-height))] max-w-4xl"
								: "project-settings-dialog h-(--size-settings-dialog-height) max-w-[70rem] max-md:w-[calc(100vw-1rem)]",
						)}
						onOpenAutoFocus={(event) => {
							// Land on the current section (or the first field), not the close button.
							const root = contentRef.current;
							const target =
								root?.querySelector<HTMLElement>('nav button[aria-current="page"]:not(:disabled)') ??
								root?.querySelector<HTMLElement>(
									".settings-dialog-body :is(input, textarea, select, button):not(:disabled)",
								);
							if (!target) return;
							event.preventDefault();
							target.focus({ preventScroll: true });
						}}
						onCloseAutoFocus={restoreFocusOnClose}
						onPointerDownOutside={(event) => {
							if (event.detail.originalEvent === bodyPointerDown.current) {
								event.preventDefault();
								return;
							}
							// An open picker or menu takes the first outside click to close
							// itself, as Escape does; the dialog closes on the next one. A
							// tooltip is not a popup that holds the click, and neither is a
							// picker still playing its exit animation.
							const openPopup = Array.from(document.querySelectorAll("[data-radix-popper-content-wrapper]")).some(
								(wrapper) =>
									!contentRef.current?.contains(wrapper) &&
									wrapper.firstElementChild?.getAttribute("data-state") !== "closed" &&
									wrapper.querySelector('[role="dialog"], [role="menu"], [role="listbox"]'),
							);
							if (openPopup) event.preventDefault();
						}}
						onEscapeKeyDown={(event) => {
							const target = event.target instanceof Element ? event.target : null;
							// In-place edits and login flows take Escape themselves.
							if (target?.closest("[data-settings-inline-edit]")) {
								event.preventDefault();
								return;
							}
							if (contentRef.current?.contains(event.target as Node)) return;
							const activeElement = document.activeElement instanceof Element ? document.activeElement : null;
							const nestedPopup = [target, activeElement].some((element) =>
								element?.closest('[role="menu"], [role="listbox"], [data-radix-popper-content-wrapper]'),
							);
							if (nestedPopup) event.preventDefault();
						}}
						ref={contentRef}
					>
						<SwipeNavigation containerRef={contentRef} navigation={layer.navigation} />
						<div className={cn("flex min-h-0", compact ? "flex-auto" : "h-full max-md:flex-col")}>
							<aside className={cn(
								"flex w-48 shrink-0 flex-col border-r border-(--color-border-settings-dialog-header) bg-card",
								!compact && "overflow-y-auto max-md:max-h-[35%] max-md:w-full max-md:border-b max-md:border-r-0",
								wrapNavigation && "md:w-52",
							)}>
								<p className={!compact ? "flex h-14 shrink-0 items-center px-5 text-sm font-semibold max-md:sr-only" : "px-3 pb-1 pt-1.5 text-2xs font-medium tracking-normal text-muted-foreground/60"}>
									{navLabel ?? "Project settings"}
								</p>
								<nav aria-label="Settings sections" className={cn(
									"flex flex-col gap-0.5 p-2 pt-0",
									!compact && "gap-1 px-3 max-md:flex-row max-md:px-2 max-md:pt-2",
									wrapNavigation && "max-sm:grid max-sm:grid-cols-2",
								)}>
									{layer.navItems.map(({ id, label, icon: Icon, active, disabled, onSelect }) => (
										<Pressable
											aria-current={active ? "page" : undefined}
											className={cn(
												NAV_ROW_HIGHLIGHT_HOST_CLASS,
												"flex h-8 w-full items-center gap-2 rounded-lg px-2.5 text-sm font-medium text-muted-foreground disabled:cursor-not-allowed disabled:opacity-50",
												!compact && "h-9 max-md:min-w-0 max-md:justify-center max-md:px-1 max-md:[&>span]:flex-none max-sm:[&>svg]:hidden",
												wrapNavigation && "max-md:[&>svg]:hidden",
											)}
											data-active={active}
											disabled={disabled}
											key={id}
											onClick={onSelect}
										>
											<NavRowHighlight active={active} disabled={disabled} />
											<Icon aria-hidden="true" className="relative z-[1] size-icon-md shrink-0" />
											<span className="relative z-[1] min-w-0 flex-1 truncate">{label}</span>
										</Pressable>
									))}
								</nav>
								<div className="mt-auto">{footer}</div>
							</aside>
							<div className={cn("flex min-w-0 flex-1 flex-col bg-card", !compact && "min-h-0 bg-background")}>
								<DialogHeader
									className={cn(
										settingsDialogHeaderClass,
										"flex h-auto shrink-0 flex-row items-center justify-between border-b-0 py-3 pl-(--size-modal-padding) pr-3",
										!compact && "h-14 border-b max-md:pl-4",
									)}
								>
									<Dialog.Title className={cn("settings-dialog-title", !compact && "truncate")}>
										{layer.title}
										{layer.remoteHostId && (
											<span className="ml-2 text-xs font-normal text-muted-foreground">
												· {layer.remoteHostLabel ?? labelForHost(layer.remoteHostId) ?? layer.remoteHostId}
											</span>
										)}
									</Dialog.Title>
									<Dialog.Description className="sr-only">{description ?? "Manage this project's settings."}</Dialog.Description>
									{/* On narrow screens the sidebar sits above the form. Keep routine status in the fixed header. */}
									{saving && (
										<span className="ml-auto shrink-0 px-2 text-xs text-muted-foreground" role="status">
											Saving…
										</span>
									)}
									<CloseButton aria-label="Close settings" disabled={layer.cueBusy} onClick={layer.close} />
								</DialogHeader>
								<div
									key={layer.bodyKey}
									aria-busy={!layer.isBodyReady}
									className={cn(settingsDialogBodyClass, "settings-dialog-body flex-1 px-(--size-modal-padding) pt-0", !compact && "pt-5 max-md:p-4")}
								>
									<div
										className="flex min-h-0 flex-1 flex-col"
										ref={(node) => {
											if (node && bodyHost.parentElement !== node) node.appendChild(bodyHost);
										}}
									/>
								</div>
							</div>
						</div>
					</Dialog.Content>
				</Dialog.Portal>
			</Dialog.Root>
		</BackNavigationDialogScope>
	);
}
