import { useId, useState } from "react";
import { LoaderCircle, LogIn, RotateCw } from "@/components/app-icons";
import type { ModelCatalogAuthIssue } from "../hooks/useAgentModelsQuery";
import { cn } from "../lib/utils";
import { Button } from "./ui/button";

export type ModelCatalogNoticeProps = {
	agentLabel: string;
	issue: ModelCatalogAuthIssue;
	/** The daemon's own wording, kept out of the headline but one click away. */
	detail?: string;
	onLogin: () => void;
	onRetry: () => Promise<void>;
};

/**
 * The model picker could not list an agent's models because of its login.
 * Says so in plain words and offers the fix (log in) and a retry in place,
 * instead of a raw provider error and a retry buried in the model menu.
 */
export function ModelCatalogNotice({ agentLabel, issue, detail, onLogin, onRetry }: ModelCatalogNoticeProps) {
	const detailId = useId();
	const [showDetail, setShowDetail] = useState(false);
	const [retrying, setRetrying] = useState(false);
	const headline = issue === "expired"
		? `${agentLabel}'s saved login has expired. It renews the next time ${agentLabel} runs, or you can log in again now.`
		: `${agentLabel} isn't logged in on this computer, so its models couldn't load.`;
	const retry = async () => {
		if (retrying) return;
		setRetrying(true);
		try {
			await onRetry();
		} catch {
			// The refreshed catalog carries any new failure as its own warning.
		} finally {
			setRetrying(false);
		}
	};
	return (
		<div
			// Only a signed-out agent is a problem to fix here. An expired token
			// renews on its own.
			className={cn("flex flex-col gap-1 text-caption", issue === "expired" ? "text-muted-foreground" : "text-warning")}
			data-testid="model-catalog-notice"
			role="status"
		>
			<div className="flex flex-wrap items-center gap-x-2 gap-y-1">
				<span className="min-w-0">{headline}</span>
				<span className="inline-flex shrink-0 items-center gap-1">
					<Button type="button" size="xs" variant="secondary" onClick={onLogin}>
						<LogIn aria-hidden="true" className="size-3.5" />
						{issue === "expired" ? "Log in again" : "Log in"}
					</Button>
					<Button type="button" size="xs" variant="ghost" disabled={retrying} onClick={() => void retry()}>
						{retrying
							? <LoaderCircle aria-hidden="true" className="size-3.5 animate-spin" />
							: <RotateCw aria-hidden="true" className="size-3.5" />}
						{retrying ? "Retrying…" : "Retry"}
					</Button>
					{detail ? (
						<Button
							type="button"
							size="xs"
							variant="quiet"
							aria-controls={detailId}
							aria-expanded={showDetail}
							onClick={() => setShowDetail((current) => !current)}
						>
							{showDetail ? "Hide details" : "Details"}
						</Button>
					) : null}
				</span>
			</div>
			{detail && showDetail ? (
				<p id={detailId} className="select-text break-words text-muted-foreground">{detail}</p>
			) : null}
		</div>
	);
}
