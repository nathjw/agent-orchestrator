import { pendingSupported, pendingLabel, pendingHelp, pickupWarning, pendingUnavailable, runEffect, draftMode, draftsOnly, destinationIssue, grantIssue, laneOptions, localExpiry, newGrant, noAccess, pausedLane, planningSettings, selectLane, unchanged, type DraftGrant } from "../../packages/product-ui/src/schedule-drafts";
import { projectChoices, type Workspace } from "../../packages/product-ui/src/schedule-workspace";
import type { AutomationCapabilities, PairedClient } from "./client";
import { Choice } from "./Choice";
import { useLive } from "./discovery";
import { readQueue } from "./queue";
import { SettingSwitch } from "./SettingSwitch";
import type { ScheduledAgent } from "./scheduledAgent";

export function useDraftAccess(client: PairedClient | undefined, caps: AutomationCapabilities | undefined, owner: Workspace, grant?: DraftGrant) {
	const destination = grant && destinationIssue(caps, owner, grant);
	const project = grant?.projectId ?? "";
	const query = useLive(grant && !destination ? client : undefined, project, "automation-lanes",
		async (api, signal) => (await readQueue(api, project, signal)).lanes);
	const lanes = query.verified ? query.value : undefined;
	const options = laneOptions(lanes ?? [], project);
	const issue = grant && (destination || (query.error ? "Couldn’t read destination lanes. Refresh settings." : grantIssue(caps, owner, grant, lanes)));
	const paused = options.find(l => l.value === grant?.laneId)?.paused;
	return { issue, options, paused, checking: query.loading, refresh: query.refresh };
}

export async function recheckGrant(client: PairedClient, signal: AbortSignal, caps: AutomationCapabilities, owner: Workspace, grant: DraftGrant, replay?: DraftGrant) {
	return destinationIssue(caps, owner, grant) || grantIssue(caps, owner, grant, (await readQueue(client, grant.projectId, signal)).lanes, replay);
}

export function PendingSwitch({ on, disabled, change, saved }: {
	on: boolean; disabled: boolean; change: (on: boolean) => void; saved?: DraftGrant;
}) {
	return <>
		<SettingSwitch label={pendingLabel} enabled={on} disabled={disabled} change={change}
			help={saved ? "Saved setting · " + draftMode(saved) : pendingHelp} />
		{on && <p className="request-notice" role="note">{pickupWarning}</p>}
		{saved && <small>{runEffect}</small>}
	</>;
}

export function DraftSettings({ c, owner, grant, agent, access, change, refresh }: {
	c: AutomationCapabilities; owner: Workspace; grant?: DraftGrant; agent: ScheduledAgent; access: ReturnType<typeof useDraftAccess>;
	change: (grant?: DraftGrant) => void; refresh: () => void;
}) {
	const host = c.draftGrantHostId;
	const supported = pendingSupported(c, grant);
	const update = (patch: Partial<DraftGrant>) => grant && change({ ...draftsOnly(grant), ...patch });
	const current = agent.current;
	return <>
		<SettingSwitch label="Create work items" enabled={!!grant} help={draftMode(grant)}
			disabled={!host || owner === null} change={on => change(on && host ? newGrant(host, owner) : undefined)} />
		{!grant ? <p>{noAccess}</p> : <>
			{owner ? <strong>Project · {owner}</strong> :
				<Choice label="Destination project" value={grant.projectId} change={projectId => update({ projectId, laneId: "", lead: {} })}
					rows={[["", "Choose a project", true], ...projectChoices(c).map(({ value, label }): [string, string] => [value, label])]} />}
			{grant.projectId && <Choice label="Destination lane" value={grant.laneId}
				change={id => update(selectLane(id, current?.settings.worker || "", current?.selected?.id, current?.settings.effort || current?.selected?.defaultEffort))}
				rows={[["", "Choose a lane", true], ...access.options.map(({ value, label }): [string, string] => [value, label])]} />}
			{access.issue && <><p role="alert">{access.issue}</p><button className="ghost" onClick={refresh}>Refresh settings</button></>}
			{access.paused && <p className="hint">{pausedLane}</p>}
			<label>Drafts per run including retries<input type="number" min={1} max={10} value={grant.maxDrafts || ""}
				onChange={e => update({ maxDrafts: Number(e.target.value) })} /></label>
			<label>Expires (local time)<input type="datetime-local" value={localExpiry(grant.expiresAt)}
				onChange={e => update({ expiresAt: e.target.value ? new Date(e.target.value).toISOString() : "" })} /></label>
			{(c.markPending !== undefined || grant.markPending) && <>
				<PendingSwitch on={supported && !!grant.markPending} disabled={!supported || !grant.markPending && !!access.issue}
					change={markPending => update({ markPending })} />
				{!supported && <p role="alert">{pendingUnavailable}</p>}
				<p>AO agent · {agent.recipient}<br />Tool approval policy · {agent.policy.summary}</p>
			</>}
			{grant.laneId && <><strong>{planningSettings(grant.lead)}</strong><small>Publishing, Auto Review and Auto Merge off</small></>}
			<p className="hint">{!grant.markPending && "Drafts await human approval."} {unchanged}</p>
			<small>{agent.modelLabel} · {owner || "No repository"}</small>
		</>}
	</>;
}
