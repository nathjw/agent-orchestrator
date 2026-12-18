import { TimelineRow } from "./TimelineTimestamp";
import { useTranslation } from "react-i18next";
import { ChevronRight } from "@/components/app-icons";
import { TurnDuration } from "./ChatTimelineItems";

/**
 * The head of a settled turn: "Worked for 12s". With work to fold it is the fold,
 * "Worked for 12s ›", opening onto the steps; a turn that went straight to its
 * answer has nothing to open, so the same words sit there as plain text.
 */
export function TurnWorkSummary({
	durationMs,
	at,
	hasWork,
	open,
	onOpenChange,
}: {
	durationMs?: number;
	at?: string;
	/** Steps are revealed in place in the timeline, interleaved with persistent rows. */
	hasWork: boolean;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation();
	// The flex gap draws the space between the words and the time; the space itself is
	// for the text a screen reader or a copy reads, "Worked for 12s".
	const label = (
		<>
			{t("chat.workedFor")}
			{durationMs !== undefined ? <>{" "}<TurnDuration durationMs={durationMs} /></> : null}
		</>
	);
	if (!hasWork) {
		// Same box and text edge as the fold's trigger below, so a turn with work and
		// one without line up, and nothing moves if a turn gains steps to fold.
		return (
			<TimelineRow at={at} label="Started"><div className="flex h-7 select-none items-center gap-1 text-sm text-muted-foreground" data-turn-worked-label="">
				{label}
			</div></TimelineRow>
		);
	}
	return (
		<TimelineRow at={at} label="Started">
			<button
				type="button"
				aria-expanded={open}
				onClick={() => onOpenChange(!open)}
				className="chat-worked-trigger group flex h-7 w-full select-none items-center gap-1 rounded-lg px-0 py-0 text-left text-sm font-normal text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
			>
				{label}
				<ChevronRight
					aria-hidden="true"
					className="size-3.5 shrink-0 transition-transform duration-200 group-aria-expanded:rotate-90 motion-reduce:transition-none"
				/>
			</button>
			<span data-cost-subtotal="" className="empty:hidden" />
		</TimelineRow>
	);
}
