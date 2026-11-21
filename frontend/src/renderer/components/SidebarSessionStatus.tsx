import { useEffect, useRef, useState } from "react";
import { CircleAlert, GitMerge, GitPullRequest, LoaderCircle } from "@/components/app-icons";
import { getSessionRowIndicator, type SessionRowMarker } from "../lib/session-presentation";
import { useSessionUnread } from "../stores/session-read-store";
import type { WorkspaceSession } from "../types/workspace";
import { cn } from "../lib/utils";

// The icons a row or a collapsed project can show, plus the working
// spinner. 12px with a -2px side margin, so the slot is the 8px the old dot used.
// Each state has its own glyph, so colour is never the only difference: a red
// alert needs you now, an orange alert is a person's review next, a green pull
// request is ready to merge.
const SESSION_MARKER_ICONS = {
	attention: { Icon: CircleAlert, tone: "text-destructive" },
	ready: { Icon: GitPullRequest, tone: "text-status-ready" },
	review: { Icon: CircleAlert, tone: "text-status-in-review" },
	// Done, so it sits a step below the colours that ask something of you.
	merged: { Icon: GitMerge, tone: "text-status-merged opacity-70" },
} as const satisfies Record<SessionRowMarker, { Icon: unknown; tone: string }>;

export function SessionMarkerIcon({
	marker,
	popped,
	onPopEnd,
	...rest
}: {
	marker: SessionRowMarker;
	popped?: boolean;
	onPopEnd?: () => void;
} & Record<`data-${string}`, string | undefined>) {
	const { Icon, tone } = SESSION_MARKER_ICONS[marker];
	return (
		<Icon
			className={cn("-mx-0.5 size-3", tone, popped && "session-marker-pop")}
			data-session-marker={marker}
			onAnimationEnd={onPopEnd}
			{...rest}
		/>
	);
}

// A row flags only what the user has something to do about, a spinner while
// its agent works (ahead of any marker), and otherwise a quiet dot. A marker that appears after the row is on screen pops in once; one already
// there on mount does not.
export function SessionStatusDot({
	session,
	indicator,
}: {
	session: WorkspaceSession;
	indicator: ReturnType<typeof getSessionRowIndicator>;
}) {
	// A working agent shows the spinner even when its PR has a state to flag:
	// the agent may be on another PR, and the hover card has the PR detail.
	// The marker returns once the agent stops.
	const working = indicator === "working";
	const marker = working ? null : indicator;
	// Filled until the user has opened the session since it last changed.
	const unread = useSessionUnread(session);
	const previous = useRef(marker);
	const [popped, setPopped] = useState(false);
	useEffect(() => {
		if (previous.current !== marker && marker) setPopped(true);
		previous.current = marker;
	}, [marker]);
	// Rows with nothing to flag still get a quiet dot, so every title starts on
	// the same column: filled while unread, hollow once the user has read it.
	const stopped = session.activity?.state === "exited" || session.status === "exited" || session.status === "no_signal";
	return (
		<span aria-hidden="true" className="relative z-[1] inline-flex shrink-0 items-center justify-center px-1.5">
			{marker ? (
				<SessionMarkerIcon
					data-session-status={session.status}
					marker={marker}
					onPopEnd={() => setPopped(false)}
					popped={popped}
				/>
			) : working ? (
				<LoaderCircle
					className="-mx-0.5 size-3 animate-spin text-muted-foreground motion-reduce:animate-none"
					data-session-status={session.status}
					data-session-spinner=""
				/>
			) : (
				<span
					className="-mx-0.5 inline-flex size-3 items-center justify-center"
					data-session-idle={stopped ? "stopped" : "idle"}
					data-session-status={session.status}
				>
					<span
						className={cn(
							"size-2 rounded-full",
							unread ? "bg-muted-foreground/60" : "border border-muted-foreground/60",
						)}
					/>
				</span>
			)}
		</span>
	);
}
