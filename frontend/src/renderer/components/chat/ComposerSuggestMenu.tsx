/**
 * The composer's suggestion list.
 *
 * Presentation only: it renders ranked rows and reports clicks. Which rows exist,
 * which is highlighted, and what a selection inserts are all decided by the
 * composer, so the keyboard and the mouse cannot disagree about what is selected.
 *
 * The positioned portal escapes the composer dock's scroll clipping. Its focus
 * management is disabled: the editor owns keyboard handling and keeps focus
 * while typing, following the listbox pattern (`aria-activedescendant` on the
 * input rather than a focus move).
 */

import { useCallback, useEffect, useRef, useState } from "react";
import { CornerDownLeft } from "@/components/app-icons";
import { useEdgeFadeRef } from "../../hooks/useEdgeFade";
import { cn } from "../../lib/utils";
import { Pressable } from "../ui/pressable";
import { Popover, PopoverAnchor, PopoverContent } from "../ui/popover";
import { composerFileIcon } from "./composerFileIcon";
import type { Suggestion, TriggerKind } from "./composerSuggest";

export function ComposerSuggestMenu({
	id,
	kind,
	items,
	highlighted,
	onPick,
	onDismiss,
	truncated,
}: {
	/** Shared with the editor's `aria-controls`, so the pairing is announced. */
	id: string;
	kind: TriggerKind;
	items: Suggestion[];
	highlighted: number;
	onPick: (value: string) => void;
	onDismiss: (reason: "escape" | "outside" | "inactive") => void;
	/** The candidate list was capped by the daemon, so it is not exhaustive. */
	truncated?: boolean;
}) {
	const list = useRef<HTMLUListElement>(null);
	const [anchor, setAnchor] = useState<HTMLSpanElement | null>(null);
	// Session panes stay mounted when another tab is selected. Close the layer
	// when its ancestry becomes inactive so it cannot intercept document Escape.
	useEffect(() => {
		if (!anchor) return;
		const dismissInactive = () => {
			if (anchor.closest("[inert], [hidden]")) onDismiss("inactive");
		};
		const observer = new MutationObserver(dismissInactive);
		for (let parent = anchor.parentElement; parent; parent = parent.parentElement) {
			observer.observe(parent, { attributes: true, attributeFilter: ["inert", "hidden"] });
		}
		dismissInactive();
		return () => observer.disconnect();
	}, [anchor, onDismiss]);
	const previousHighlighted = useRef(highlighted);
	// The portal mounts after this component's layout effects. Attach to the
	// actual list mount, including each reopening and portal-container change.
	const edgeFadeRef = useEdgeFadeRef<HTMLUListElement>();
	const listRef = useCallback((node: HTMLUListElement | null) => {
		list.current = node;
		edgeFadeRef(node);
	}, [edgeFadeRef]);

	// Keep the highlighted row visible when it moves by keyboard past the edge of
	// the scroll area.
	useEffect(() => {
		const previous = previousHighlighted.current;
		previousHighlighted.current = highlighted;
		// Index zero is visible whenever the menu opens or its results re-rank.
		// Calling scrollIntoView for it forced a synchronous layout on every typed
		// character, which made `/` and `@` suggestions hitch the composer. It
		// still needs a scroll when filtering reset a keyboard selection to zero.
		if (highlighted === 0 && previous === 0 && (list.current?.scrollTop ?? 0) <= 1) return;
		const row = list.current?.querySelector<HTMLElement>(`[data-index="${highlighted}"]`);
		row?.scrollIntoView({ block: "nearest" });
	}, [highlighted, items]);

	if (items.length === 0) return null;

	return (
		<Popover open onOpenChange={(open) => { if (!open) onDismiss("outside"); }}>
			<PopoverAnchor asChild>
				<span ref={setAnchor} aria-hidden="true" className="pointer-events-none absolute inset-x-0 top-0 h-px" />
			</PopoverAnchor>
			<PopoverContent
				portalContainer={anchor?.closest<HTMLElement>(".cursor-chat-surface") ?? undefined}
				role="presentation"
				onEscapeKeyDown={(event) => {
					// Always stop Radix's fallback dismissal, including IME candidate
					// cancellation, which belongs to the input method rather than us.
					event.preventDefault();
					if (event.isComposing || event.keyCode === 229) return;
					onDismiss("escape");
				}}
				onInteractOutside={(event) => {
					// Editor and form padding preserve the live caret and completion.
					if (event.target instanceof Node &&
						(anchor?.parentElement?.contains(event.target) || event.target === anchor?.closest("form"))) event.preventDefault();
				}}
				align="start"
				side="top"
				collisionPadding={8}
				onOpenAutoFocus={(event) => event.preventDefault()}
				onCloseAutoFocus={(event) => event.preventDefault()}
				className="flex w-[min(var(--radix-popover-trigger-width),28rem)] max-h-[var(--radix-popover-content-available-height)] flex-col overflow-hidden p-1"
				// The composer owns the keyboard; a pointerdown here must not pull focus
				// out of the textarea on its way to the click.
				onMouseDown={(event) => event.preventDefault()}
			>
				<ul
					ref={listRef}
					id={id}
					role="listbox"
					// Rows are 32px, so the edge fade is short enough to leave a row readable.
					// The scroll padding keeps a keyboard-highlighted row clear of it.
					className="model-menu-scroll edge-fade flex min-h-0 max-h-64 scroll-py-4 flex-col overflow-y-auto overscroll-contain [--edge-fade-size:16px]"
				>
					{items.map((item, index) => {
						const active = index === highlighted;
						const badge = displayBadge(item.badge);
						const Icon = kind === "file" ? composerFileIcon(item.value) : undefined;
						return (
							<li key={item.value} data-index={index}>
								<Pressable
									tabIndex={-1}
									role="option"
									id={`${id}-option-${index}`}
									aria-selected={active}
									onClick={() => onPick(item.value)}
									className={cn(
										"flex h-8 w-full items-center gap-2 rounded-sm px-2 text-left text-xs text-muted-foreground outline-none !transition-none",
										active
											? "bg-interactive-active text-foreground"
											: "bg-transparent hover:bg-interactive-hover hover:text-foreground",
									)}
								>
									{Icon ? (
										<Icon aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground" />
									) : null}
									{/* Name first, then its description or folder on the same line,
									    so a row stays one line tall. In the `/` menu the name is
									    what the eye scans for, so it reads bright and its
									    description stays quiet at the same size. A file's folder
									    stays smaller. */}
									<span className="flex min-w-0 flex-1 items-baseline gap-2">
										<span
											className={cn(
												"truncate",
												item.detail ? "max-w-3/5 shrink-0" : "min-w-0",
												kind === "skill" && "text-foreground",
											)}
										>
											{item.label}
										</span>
										{item.detail ? (
											<span
												className={cn(
													"min-w-0 flex-1 truncate text-muted-foreground",
													kind === "file" && "text-caption",
												)}
											>
												{item.detail}
											</span>
										) : null}
									</span>
									{badge ? <span className="shrink-0 text-micro text-muted-foreground">{badge}</span> : null}
									{active ? (
										<span
											aria-label="Press Tab or Enter to insert"
											className="flex shrink-0 items-center text-muted-foreground"
										>
											<CornerDownLeft aria-hidden="true" className="size-3" />
										</span>
									) : null}
								</Pressable>
							</li>
						);
					})}
				</ul>

				{truncated ? (
					// Said out loud rather than letting a capped list read as the whole
					// worktree: a file that is missing because of the cap looks identical to
					// one that does not exist.
					<p className="mt-1 border-t border-border px-2 pt-1.5 pb-0.5 text-micro text-muted-foreground">
						Showing part of a large worktree — type more to narrow it.
					</p>
				) : null}
			</PopoverContent>
		</Popover>
	);
}

function displayBadge(badge?: string): string | undefined {
	if (!badge || badge.toLowerCase() === "agent") return undefined;
	return badge.toLowerCase() === "ao" ? "Orchestrator" : badge;
}
