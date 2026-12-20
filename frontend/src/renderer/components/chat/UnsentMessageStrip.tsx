import { useState } from "react";
import { Check, ChevronDown, CircleAlert, Copy, Loader2, RotateCw, Trash2 } from "@/components/app-icons";
import { Button } from "../ui/button";
import { cn } from "../../lib/utils";

/**
 * A sent message whose delivery was never confirmed, shown above the composer.
 * It keeps the box free: the person sees exactly what Retry would send, retries
 * it with the same delivery id, or discards it (with a short undo).
 */
export function UnsentMessageStrip(props:
	| {
		discarded?: false;
		text: string;
		attachmentCount: number;
		/** The retry is in flight. */
		sending: boolean;
		retryDisabled: boolean;
		onRetry: () => void;
		onDiscard: () => void;
	}
	| { discarded: true; onUndo: () => void },
) {
	const [expanded, setExpanded] = useState(false);

	if (props.discarded) {
		return (
			<div className="overflow-hidden rounded-[var(--radius-chat-composer)] border border-border bg-surface" data-testid="unsent-message-strip" role="status">
				<div className="flex h-10 w-full min-w-0 items-center gap-2.5 px-3 text-xs text-muted-foreground">
					<Check aria-hidden="true" className="size-3.5 shrink-0" />
					<span className="min-w-0 flex-1 truncate">Unsent message discarded</span>
					<Button type="button" variant="quiet" size="sm" onClick={props.onUndo}>Undo</Button>
				</div>
			</div>
		);
	}

	const { text, attachmentCount, sending, retryDisabled, onRetry, onDiscard } = props;
	const preview = text.replace(/\s+/g, " ").trim() || "Attachments only";
	return (
		<div className="overflow-hidden rounded-[var(--radius-chat-composer)] border border-border bg-surface" data-testid="unsent-message-strip">
			<div className="flex h-10 w-full min-w-0 items-center gap-2.5 overflow-hidden pl-3 pr-1.5">
				{sending ? (
					<Loader2 aria-hidden="true" className="size-3.5 shrink-0 animate-spin text-muted-foreground motion-reduce:animate-none" />
				) : (
					<CircleAlert aria-hidden="true" className="size-3.5 shrink-0 text-status-needs-you" />
				)}
				<span className={cn("shrink-0 text-xs font-medium", sending ? "text-muted-foreground" : "text-status-needs-you")}>
					{sending ? "Sending…" : "Not sent"}
				</span>
				<p className={cn("min-w-0 flex-1 truncate text-xs leading-relaxed", sending ? "text-muted-foreground" : "text-foreground")} title={expanded ? undefined : text}>
					{expanded ? "Retry sends exactly this message with the same delivery ID, so it can’t arrive twice." : preview}
				</p>
				{sending ? null : (
					<div className="flex shrink-0 items-center gap-0.5 whitespace-nowrap">
						<Button
							type="button"
							variant="quiet"
							size="icon-sm"
							onClick={() => setExpanded((open) => !open)}
							aria-expanded={expanded}
							aria-label={expanded ? "Hide the full message" : "Show the full message"}
							title={expanded ? "Hide the full message" : "Show the full message"}
						>
							<ChevronDown aria-hidden="true" className={cn("size-3.5 shrink-0 transition-transform duration-150 motion-reduce:transition-none", expanded && "rotate-180")} />
						</Button>
						<Button type="button" variant="quiet" size="sm" disabled={retryDisabled} onClick={onRetry} title="Retry sends exactly this message with the same delivery ID, so it can’t arrive twice." className="gap-1.5">
							<RotateCw aria-hidden="true" className="size-3.5 shrink-0" />
							Retry
						</Button>
						<Button
							type="button"
							variant="destructive-ghost"
							size="icon-sm"
							onClick={onDiscard}
							aria-label="Discard unsent message"
							title="Discard unsent message"
						>
							<Trash2 aria-hidden="true" className="size-3.5 shrink-0" />
						</Button>
					</div>
				)}
			</div>
			{expanded && !sending ? (
				<div className="border-t border-border">
					<pre className="max-h-40 overflow-auto whitespace-pre-wrap break-words px-3 py-2.5 font-mono text-xs leading-relaxed text-muted-foreground">{text}</pre>
					<div className="flex items-center justify-between px-3 pb-2 text-xs text-muted-foreground">
						<span>{attachmentCount > 0 ? `Attachments: ${attachmentCount}` : null}</span>
						<Button type="button" variant="quiet" size="sm" onClick={() => void navigator.clipboard?.writeText(text)} className="gap-1.5">
							<Copy aria-hidden="true" className="size-3.5 shrink-0" />
							Copy
						</Button>
					</div>
				</div>
			) : null}
		</div>
	);
}
