import { useTranslation } from "react-i18next";
import type { MessageKey } from "../../i18n/messages";
import { SessionLabelLink } from "./ChatMarkdown";
import { Bot, ChevronDown } from "../app-icons";

export interface CheckpointPause {
	id: string;
	state: string;
	checkpoint: string;
	reason: string;
	leadSessionId?: string;
	continuation?: string;
}

const labels: Record<string, MessageKey> = {
	requested: "chat.pause.requested", acknowledged: "chat.pause.acknowledged", paused: "chat.pause.paused",
	resuming: "chat.pause.resuming", resumed: "chat.pause.resumed", cancelled: "chat.pause.cancelled",
};

/** Recognize only the daemon's bounded, correlated protocol envelope. */
export function readCheckpointPause(text: string): CheckpointPause | undefined {
	const lines = text.split("\n");
	const header = /^\[AO (pause requested|paused|resume|pause cancelled): ([A-Za-z0-9_-]{1,96})\]$/.exec(lines[0] ?? "");
	if (!header || !lines[1]?.startsWith("Checkpoint: ") || !lines[2]?.startsWith("Reason: ")) return undefined;
	const state = { "pause requested": "requested", paused: "paused", resume: "resumed", "pause cancelled": "cancelled" }[header[1]!];
	if (!state) return undefined;
	return { id: header[2]!, state, checkpoint: lines[1].slice(12), reason: lines[2].slice(8), leadSessionId: lines.find((line) => line.startsWith("Lead: "))?.slice(6), continuation: state === "resumed" ? lines.find((line) => line.startsWith("Continue from this checkpoint."))?.slice(30).trim() : undefined };
}

/** A workflow receipt, with executable instructions kept in the disclosure. */
export function CheckpointPausePost({ pause, originalText, createdAt, sessionId, projectId, name }: { sessionId?: string; projectId?: string; name?: string; pause: CheckpointPause; originalText?: string; createdAt: string }) {
	const { t } = useTranslation();
	const label = t(labels[pause.state] ?? "chat.pause.title");
	return <article aria-label={label} data-testid="checkpoint-pause" className="my-2 rounded-md border border-border bg-surface px-3 py-2 text-sm">
		<div className="flex items-center gap-2"><Bot aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" /><span className="font-medium">{label}</span>{sessionId && projectId && <SessionLabelLink href={`ao://sessions/${encodeURIComponent(projectId)}/${encodeURIComponent(sessionId)}`} className="ml-auto text-xs text-muted-foreground hover:underline">{name || t("chat.pause.lead")}</SessionLabelLink>}</div>
		<p className="mt-1 break-words">{pause.checkpoint}</p>
		<p className="mt-0.5 break-words text-xs text-muted-foreground">{pause.reason}</p>
		{pause.continuation && <p className="mt-1 break-words">{pause.continuation}</p>}
		{pause.state === "requested" && <p className="mt-1 text-xs text-muted-foreground">{t("chat.pause.waitingForLead")}</p>}
		{pause.state === "paused" && <p className="mt-1 text-xs text-muted-foreground">{t("chat.pause.waitingForRequester")}</p>}
		<details className="group/pause mt-2 text-xs text-muted-foreground"><summary className="flex w-fit cursor-pointer list-none items-center gap-1 [&::-webkit-details-marker]:hidden"><ChevronDown aria-hidden="true" className="size-3 transition-transform group-open/pause:rotate-180" />{t("chat.pause.details")}</summary>
			<p className="mt-2">{t("chat.pause.idLabel")} <code>{pause.id}</code></p><time dateTime={createdAt}>{new Date(createdAt).toLocaleString()}</time>
			{originalText && <pre className="mt-2 max-h-64 overflow-auto whitespace-pre-wrap break-words rounded bg-background p-2">{originalText}</pre>}
		</details>
	</article>;
}
