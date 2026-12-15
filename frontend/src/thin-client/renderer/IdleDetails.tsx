import { agentLabel } from "../../renderer/lib/agent-options";
import { Button } from "../../renderer/components/ui/button";
import type { UpdateBlocker, UpdateStatus } from "./daemon-updates";

export type UpdateNavigation = {
	openSession: (projectId: string, sessionId: string, hostId: string) => void;
	openQueue: (projectId: string, hostId: string) => void;
};

const labels: Record<UpdateBlocker["kind"], string> = {
	startup: "Startup reconciliation", "task-agent": "Task agent", session: "Agent session", turn: "Chat turn",
	launch: "Session launch", "terminal-missing": "Terminal handle missing", "terminal-input": "Unfinished terminal input",
	"review-run": "Review run", reviewer: "Reviewer", install: "Agent installation", automation: "Automation run",
	"task-operation": "Task operation", interface: "Interface change", account: "Account switch",
	coordination: "Coordination request", "queue-attention": "Queue attention", queue: "Queue item",
	"runtime-install": "Host installation", login: "Sign-in", "terminal-live": "Live terminal",
	"terminal-unknown": "Terminal activity unknown", provider: "Chat provider", "side-chat": "Side chat",
	dispatch: "Dispatch in progress", unknown: "Activity unknown",
};

const probes: Record<string, [string, string]> = {
	busy: ["Background work reported", "Let provider work finish and refresh."],
	"missing-owner": ["Expected Chat controller missing", "Inspect the session or reviewer and check its recovery status."],
	"not-ready": ["Controller not ready", "Wait for the controller to connect or recover."],
	"in-flight": ["Operation in progress", "Wait for the operation to finish."],
	"inventory-changed": ["Controller inventory changed", "Refresh after activity settles."],
	unsupported: ["Idle check unsupported", "This provider cannot confirm idle. Inspect its work before stopping the session or reviewer."],
	timeout: ["Idle check timed out", "Check the provider connection and refresh."],
	"probe-error": ["Idle check failed", "Check provider health on this host and refresh."],
	unchecked: ["Idle check incomplete", "Refresh to retry the inventory."],
};

function guidance(row: UpdateBlocker) {
	switch (row.kind) {
		case "provider": return probes[row.probe ?? ""]?.[1] ?? "Check the provider on this host.";
		case "side-chat": return row.probe === "open" ? "Finish work and close the side chat." : "Check side chat recovery and refresh.";
		case "reviewer": case "review-run": return "Inspect the review. Stop the reviewer only if its work is finished.";
		case "queue-attention": case "coordination": return row.turnState === "completed"
			? "The turn completed. Check the outstanding request and its owner." : "Check the request and its target session.";
		case "terminal-live": case "terminal-missing": case "terminal-unknown": case "terminal-input":
			return "Inspect the terminal on this host. Close it when work has finished.";
		case "login": return "Finish sign-in or cancel it from the host’s agent settings.";
		case "unknown": return "Refresh status. If this persists, check the daemon on this host.";
		default: return "";
	}
}

const timestamp = new Intl.DateTimeFormat(undefined, {
	month: "short", day: "numeric", year: "numeric", hour: "numeric", minute: "2-digit", second: "2-digit", timeZoneName: "short",
}).format;

export function elapsed(ms: number) {
	if (ms < 0) return "Host clock changed";
	const minutes = Math.floor(ms / 60_000);
	if (!minutes) return "<1 min";
	return minutes < 60 ? `${minutes} min` : `${Math.floor(minutes / 60)} h ${minutes % 60} min`;
}

export function schedulerWarning({ mode, hostTime, waitingSince, decisionAt }: UpdateStatus) {
	if (!hostTime || !waitingSince) return;
	const age = hostTime - (decisionAt || waitingSince);
	if (age <= (mode === "asb" ? 360_000 : 120_000)) return;
	const advice = mode === "asb" ? "Check the ASB scheduled task and deployment log." : "Check the daemon service journal on the host.";
	return `No new install decision for ${elapsed(age)}. ${advice}`;
}

function groupFindings(rows: UpdateBlocker[]) {
	const groups = new Map<string, UpdateBlocker[]>();
	for (const row of rows) {
		const key = JSON.stringify([row.kind, row.projectId, row.sessionId, row.reviewId, row.itemId, row.harness,
			row.sessionState, row.terminated, row.lifecycle, row.reviewerState, row.probe, row.state, row.turnState, row.itemState]);
		const group = groups.get(key);
		if (group) group.push(row);
		else groups.set(key, [row]);
	}
	return groups;
}

function Finding({ rows, hostId, navigation }: { rows: UpdateBlocker[]; hostId: string; navigation?: UpdateNavigation }) {
	const row = rows[0];
	const probe = row.kind === "provider" ? probes[row.probe ?? ""]?.[0] : undefined;
	const state = probe || row.probe?.replaceAll("-", " ") || (row.state !== row.reviewerState && row.state !== row.sessionState ? row.state : undefined);
	const title = [labels[row.kind] ?? "Activity unknown", state, rows.length > 1 && `× ${rows.length}`].filter(Boolean).join(" · ");
	const owner = [row.projectId, row.sessionId, row.sessionState, row.terminated && "terminated", row.lifecycle,
		row.harness && agentLabel(row.harness)].filter(Boolean).join(" · ");
	const reviewer = [row.reviewId && `Reviewer ${row.reviewId}`, row.reviewerState].filter(Boolean).join(" · ");
	const hint = guidance(row);
	return (
		<details className="border-t border-border py-2">
			<summary className="cursor-pointer">
				<strong>{title}</strong>
				{owner && <span className="ml-2 text-muted-foreground">{owner}</span>}
				{reviewer && <span className="block pl-3">{reviewer}</span>}
				{row.itemId && <span className="block pl-3">{row.itemId} · {row.itemState || "state unknown"}</span>}
				{row.turnState && row.kind !== "turn" && <span className="block pl-3">Chat {rows.length === 1 ? "turn" : "turns"} · {row.turnState}</span>}
			</summary>
			<div className="space-y-1 pl-3 pt-2">
				{hint && <p>{hint}</p>}
				{navigation && (row.sessionId || row.itemId) && <div className="flex flex-wrap gap-2">
					{row.sessionId && <Button size="xs" variant="secondary"
						onClick={() => navigation.openSession(row.projectId ?? "", row.sessionId!, hostId)}>
						{row.lifecycle === "archived" ? "Open archived session" : "Open session"}
					</Button>}
					{row.projectId && row.itemId && <Button size="xs" variant="secondary"
						onClick={() => navigation.openQueue(row.projectId!, hostId)}>Open queue</Button>}
				</div>}
				<ul className="max-h-48 overflow-y-auto text-muted-foreground">
					{rows.map((entry, index) => <li className="py-1" key={index}>
						{[entry.id !== row.reviewId && entry.id !== row.sessionId && entry.id !== row.itemId && entry.id, entry.turnId && entry.turnId !== entry.id && `Turn ${entry.turnId}`, timestamp(entry.evaluatedAt)].filter(Boolean).join(" · ")}
					</li>)}
				</ul>
			</div>
		</details>
	);
}

export function IdleDetails({ status, current, navigation }: { status: UpdateStatus; current: boolean; navigation?: UpdateNavigation }) {
	const { hostId, checkedAt, waitingSince, hostTime, idleCheckedAt, decisionAt, nextIdleRetryAt, blockers = [] } = status;
	const asb = status.mode === "asb";
	const age = hostTime && idleCheckedAt ? hostTime - idleCheckedAt : undefined;
	const stale = age !== undefined && (age < 0 || age > (asb ? 360_000 : 120_000));
	const warning = current && schedulerWarning(status);
	const omitted = blockers.reduce((n, row) => n + (row.omitted ?? 0), 0);
	return (
		<div className="space-y-2 [overflow-wrap:anywhere]">
			<div className="flex flex-wrap gap-x-4 gap-y-1 text-muted-foreground">
				{waitingSince && hostTime && <span>Waiting {elapsed(hostTime - waitingSince)} · since {timestamp(waitingSince)}</span>}
				{checkedAt > 0 && <span>Release discovered · {timestamp(checkedAt)}</span>}
				{decisionAt && <span>Install decision · {timestamp(decisionAt)} · {status.reason || "Deferred"}</span>}
				<span>Idle check · {idleCheckedAt ? timestamp(idleCheckedAt) : "No current snapshot"}</span>
				{nextIdleRetryAt && <span>Expected idle retry · {timestamp(nextIdleRetryAt)}</span>}
			</div>
			{asb && <p>ASB polls every minute and may wait five minutes after a deferral. The host scheduler sets the next retry.</p>}
			{warning && <p className="text-warning">{warning}</p>}
			{(!current || stale) && <p className="text-warning">Last known findings may be stale. {current ? "Refresh status to check again." : "Reconnect to refresh."}</p>}
			{idleCheckedAt && !blockers.length && <p>No blockers found at this check. The installer must check again before switching.</p>}
			{blockers.length > 0 && <div>
				<p className="mb-1 font-medium">Blockers at idle check · {blockers.length + omitted}</p>
				{omitted > 0 && <p>Showing {blockers.length} findings. {omitted} more omitted from large categories.</p>}
				{Array.from(groupFindings(blockers), ([key, rows]) =>
					<Finding key={key} rows={rows} hostId={hostId} navigation={current ? navigation : undefined} />)}
			</div>}
		</div>
	);
}
