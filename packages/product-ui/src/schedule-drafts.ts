import { getAgentIdentity } from "./agents";
import { projectChoices, type Workspace } from "./schedule-workspace";
import { approvalCopyFor, approvalOrder } from "./approval";

type Lead = { agent?: string; agentConfig?: { model?: string; mode?: string; effort?: string; permissions?: string } };
export type DraftGrant = {
	hostId: string; projectId: string; laneId: string; maxDrafts: number; expiresAt: string; lead: Lead; markPending?: boolean;
};
type Support = Parameters<typeof projectChoices>[0] & { draftGrantHostId?: string };
type Lane = { id: string; name: string; paused: boolean; projectId: string };

export const noAccess = "Even with full access, this agent needs separate permission to create work items.";
export const unchanged = "The agent, login, approval policy, memory source and repository access stay the same.";
export const pausedLane = "This lane is paused. The agent can create drafts but cannot move them to Pending until the lane resumes.";

export function newGrant(hostId: string, owner: Workspace): DraftGrant {
	const expiry = new Date(Date.now() + 30 * 86400000);
	expiry.setSeconds(0, 0);
	return { hostId, projectId: owner || "", laneId: "", maxDrafts: 1, expiresAt: expiry.toISOString(), lead: {} };
}

export function localExpiry(value: string) {
	const date = new Date(value);
	return Number.isFinite(date.getTime()) ? new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0, 16) : "";
}

export function selectLane(laneId: string, agent: string, model?: string, effort?: string) {
	return { laneId, lead: { agent, agentConfig: { model, ...(effort && { effort }), permissions: "default" } } };
}

export function planningSettings(lead: Lead = {}) {
	const config = lead.agentConfig;
	const policy = approvalOrder.find(mode => mode === config?.permissions);
	const label = policy ? approvalCopyFor(lead.agent)[policy].label : config?.permissions;
	return ["Planning · Chat", lead.agent && getAgentIdentity(lead.agent).label, config?.model, config?.mode, config?.effort, label].filter(Boolean).join(" · ");
}

export function sameGrant(a?: DraftGrant, b?: DraftGrant) {
	if (!a || !b) return a === b;
	const key = (g: DraftGrant) => {
		const config = g.lead?.agentConfig;
		return JSON.stringify([g.hostId, g.projectId, g.laneId, !!g.markPending, g.maxDrafts, Date.parse(g.expiresAt), g.lead?.agent,
			config?.model, config?.mode, config?.effort, config?.permissions]);
	};
	return key(a) === key(b);
}

export const pendingLabel = "Move own drafts to Pending";
export const pendingHelp = "Only unchanged drafts created in the active run qualify.";
export const pickupWarning = "A running queue may start this work without asking you again.";
export const pendingUnavailable = "Delegated approval is unavailable on this host. Review the saved grant before running.";
export const revokePending = "Saving will revoke Pending permission. New drafts will need human approval.";
const revisedDraft = "The draft changed after creation. A person needs to approve the revised item.";
export const downstream = "Publishing, Auto Review and Auto Merge off";
export const pendingEffect = "This permission is separate from the agent’s tool approval policy. It does not start a stopped queue.";
export const runEffect = "This choice applies once. Future runs keep the saved setting.";
export const stoppedQueue = "The queue is stopped. This task has not started.";

export function pendingSupported(caps?: { markPending?: boolean; draftGrantHostId?: string }, grant?: DraftGrant) {
	return caps?.markPending === true && !!grant && !!caps.draftGrantHostId && grant.hostId === caps.draftGrantHostId;
}

export function pendingDestination(grant: DraftGrant, projects?: Record<string, string>, lanes?: { value: string; label: string }[]) {
	const project = projects?.[grant.projectId];
	const lane = lanes?.find(l => l.value === grant.laneId)?.label;
	return [project && project !== grant.projectId ? project + " (" + grant.projectId + ")" : grant.projectId,
		lane && lane !== grant.laneId ? lane + " (" + grant.laneId + ")" : "Lane " + grant.laneId].join(" · ");
}

export function pendingLimits({ maxDrafts, expiresAt }: DraftGrant) {
	return `Up to ${maxDrafts} ${maxDrafts === 1 ? "draft" : "drafts"} per run including retries · Expires ${new Date(expiresAt).toLocaleString()}`;
}

export function launchPending(caps: Parameters<typeof pendingSupported>[0], grant: DraftGrant | undefined,
	action: string | undefined, override?: boolean) {
	const supported = pendingSupported(caps, grant);
	const manual = action === "run-now" && supported;
	const preview = manual && grant && override !== undefined ? { draftGrant: { ...grant, markPending: override } } : {};
	// An older host may still describe a saved grant. Only an explicit
	// policy denial or a lost override capability blocks its use.
	const unavailable = !supported && (override !== undefined || caps?.markPending === false && !!grant?.markPending);
	return { manual, preview, unavailable, recheck: override !== undefined || supported && !!grant?.markPending };
}

export function runChoice(grant: DraftGrant, on: boolean) {
	return on === !!grant.markPending ? undefined : on;
}

export function queueWait(item: Item, running?: boolean) {
	if (item.state !== "pending" || item.draft || item.startedAt || item.phase !== "pending") return;
	return running === false ? stoppedQueue : "Pending · Waiting for pickup. This task has not started.";
}

export function changedDraft(receipt: Receipt, item: Item) {
	if (!receipt.markedPendingAt && !receipt.changedDraftRefusedAt && item.draft && receipt.itemRevision &&
		item.revision > receipt.itemRevision)
		return revisedDraft;
	return undefined;
}

export function draftsOnly({ markPending: _, ...grant }: DraftGrant): DraftGrant {
	return grant;
}

export type DraftRun = {
	markPendingOverride?: boolean | null;
	releasedFrom?: number | null;
	automationOrigin?: boolean;
};

type PinnedSettings = { enabled: boolean; draftGrant?: DraftGrant };

// Dispatch withholds the saved grant on paused revisions, even for manual
// runs and retries. Apply ForRun restrictions only to an offered grant.
export function grantForRun({ enabled, draftGrant: grant }: PinnedSettings, run: DraftRun) {
	if (!enabled || !grant) return;
	if (run.releasedFrom != null || run.automationOrigin) return draftsOnly(grant);
	return run.markPendingOverride == null ? grant : { ...grant, markPending: run.markPendingOverride };
}

export function runDraftPermission(settings: PinnedSettings, run: DraftRun) {
	const effective = grantForRun(settings, run);
	const reason = run.releasedFrom != null ? "Released run" : run.automationOrigin ? "Automation event" :
		run.markPendingOverride != null ? "Run override" : undefined;
	return (effective && reason ? reason + " · " : "") + draftPermission(effective);
}

export function matchesGrantReceipt(actual?: DraftGrant, expected?: DraftGrant) {
	// The host clears Pending on a changed schedule. Never accept an upgrade.
	return sameGrant(actual, expected?.markPending && !actual?.markPending ? draftsOnly(expected) : expected);
}

export function grantFields(next?: DraftGrant, base?: DraftGrant, workspaceChanged = false, renewPending = false) {
	// Even if the destination is identical, the daemon needs an explicit
	// grant to retain Pending on a new revision.
	if (renewPending && next?.markPending) return { draftGrant: next };
	// The daemon clears the old grant on a move. An explicit reselection
	// must travel with both preview and save even when every value matches.
	if (!(workspaceChanged && next) && sameGrant(next, base)) return {};
	return next ? { draftGrant: draftsOnly(next) } : { revokeDraftGrant: true };
}

export function destinationIssue(caps: Support | undefined, owner: Workspace, grant: DraftGrant) {
	if (!caps?.draftGrantHostId || grant.hostId !== caps.draftGrantHostId)
		return "Draft creation is unavailable or the host changed. Refresh settings and review access.";
	if (owner === null || owner && owner !== grant.projectId) return "Choose the workspace project again.";
	if (!grant.projectId) return "Choose a destination project.";
	if (!projectChoices(caps).some(p => p.value === grant.projectId))
		return "Destination project is archived or unavailable. Choose another project or turn draft creation off.";
	return undefined;
}

export function laneOptions(lanes: Lane[], project: string) {
	return lanes.filter(l => l.projectId === project && /^[a-zA-Z0-9_-]{1,96}$/.test(l.id) && l.name && typeof l.paused === "boolean")
		.map(l => ({ value: l.id, label: l.name + (l.paused ? " · Paused" : ""), paused: l.paused }));
}

export function grantIssue(caps: Support | undefined, owner: Workspace, grant: DraftGrant, lanes?: Lane[], replay?: DraftGrant) {
	const problem = destinationIssue(caps, owner, grant);
	if (problem) return problem;
	if (!lanes) return "Checking destination lanes…";
	if (!grant.laneId) return "Choose a destination lane.";
	if (!laneOptions(lanes, grant.projectId).some(l => l.value === grant.laneId))
		return "This lane is no longer available. Select another lane before saving.";
	// Only an identical retry may outlive its expiry. The daemon looks up
	// the saved receipt before rejecting an undelivered, expired grant.
	const expiry = Date.parse(grant.expiresAt);
	if (!Number.isFinite(expiry) || expiry <= Date.now() && !sameGrant(grant, replay))
		return "Draft permission has expired or is missing an expiry. Choose a future date.";
	if (!Number.isInteger(grant.maxDrafts) || grant.maxDrafts < 1 || grant.maxDrafts > 10) return "Choose 1 to 10 drafts per run.";
	const config = grant.lead?.agentConfig;
	if (!grant.lead?.agent || !config || !approvalOrder.some(mode => mode === config.permissions) || !(config.model || config.mode))
		return "Choose an available model under Agent, then select a lane to review the Planning lead.";
	return undefined;
}

export type Receipt = {
	itemRevision?: number; markedPendingAt?: string | null; changedDraftRefusedAt?: string | null;
	automationId: string; revision: number; runId: string; originalRunId: string; sessionId: string;
	hostId: string; projectId: string; laneId: string; itemId: string; createdAt: string;
};
export type Source = {
	run: DraftRun & { automationId: string; id: string; revision?: number | null; sessionId?: string; retryContext?: { originalRunId: string } };
	settings?: { draftGrant?: DraftGrant };
	turn?: { sessionId: string };
};

export function staleGrant(detail?: Source, current?: { id: string; revision: number; draftGrant?: DraftGrant }) {
	const grant = detail?.settings?.draftGrant;
	if (!detail?.run.revision || !grant || !current || current.id !== detail.run.automationId ||
		current.revision <= detail.run.revision) return;
	const change = !current.draftGrant ? "Draft creation was revoked." :
		grant.markPending && !current.draftGrant.markPending ? "Pending permission was revoked." : "The automation changed.";
	return change + " This run’s grant is stale. Its original settings and receipts remain below.";
}

export function attributed(receipt: Receipt, { run, settings, turn }: Source, hostId?: string) {
	const grant = settings?.draftGrant;
	const worker = run.sessionId || turn?.sessionId;
	return !!grant && !!grant.hostId && (!hostId || hostId === grant.hostId) && !!receipt.sessionId && (!worker || worker === receipt.sessionId) &&
		Number.isFinite(Date.parse(receipt.createdAt)) && receipt.automationId === run.automationId && receipt.revision === run.revision &&
		receipt.runId === run.id && receipt.originalRunId === (run.retryContext?.originalRunId ?? run.id) &&
		receipt.hostId === grant.hostId && receipt.projectId === grant.projectId && receipt.laneId === grant.laneId &&
		[receipt.projectId, receipt.itemId].every(id => typeof id === "string" && !id.includes("..") && /^[A-Za-z0-9_-][A-Za-z0-9_.-]{0,127}$/.test(id));
}

type Item = {
	id: string; projectId: string; laneId: string; revision: number; state: string; phase: string; outcome?: string;
	draft?: boolean; startedAt?: string | null; createdAt: string; raisedByAgent?: { runId?: string; sessionId: string };
};

export function currentDraft(receipt: Receipt, item: Item) {
	if (item.id !== receipt.itemId || item.projectId !== receipt.projectId || item.raisedByAgent?.runId !== receipt.runId ||
		item.raisedByAgent?.sessionId !== receipt.sessionId || !Number.isSafeInteger(item.revision) || item.revision < 1 ||
		!Number.isFinite(Date.parse(item.createdAt))) return;
	const state = item.state === "pending" && item.draft ? "Draft · Waiting for human approval" :
		item.outcome || (item.state === "in_progress" ? item.phase : item.state);
	if (!state) return;
	return "Now · " + state[0].toUpperCase() + state.slice(1).replaceAll("_", " ") + " · v" + item.revision + (receipt.laneId === item.laneId ? "" : " · Lane " + item.laneId);
}

export const deletedDraft = "This item has since been deleted. Its original receipt remains here.";

export const pendingWarning = "May mark its own unchanged drafts pending. A running queue can pick them up immediately.";

export function draftMode(grant?: DraftGrant) {
	return grant?.markPending ? "Drafts and Pending" : grant ? "Drafts only" : "Off";
}

export function grantSummary(grant: DraftGrant) {
	const { maxDrafts, projectId, laneId, expiresAt } = grant;
	return `Up to ${maxDrafts} ${maxDrafts === 1 ? "draft" : "drafts"} per run including retries · Project ${projectId} · Lane ${laneId} · Expiry ${new Date(expiresAt).toLocaleString()} · ${planningSettings(grant.lead)}`;
}

export function draftPermission(grant?: DraftGrant, enabled = true) {
	if (!grant) return "Draft creation off · No work items";
	const { projectId, laneId, expiresAt } = grant;
	if (!projectId || !laneId) return "Draft creation · Choose a destination and lane.";
	if (!Number.isFinite(Date.parse(expiresAt))) return "Draft creation · Choose an expiry.";
	const status = !enabled ? "Draft creation is off while paused. When active · " :
		Date.parse(expiresAt) <= Date.now() ? "Draft permission expired. Saved settings · " : "";
	const permission = grant.markPending ? pendingWarning : "Drafts only";
	return status + permission + " · " + grantSummary(grant) + (grant.markPending ? "" : " · Drafts await human approval.");
}
