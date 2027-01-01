import { pendingSupported, pendingLabel, pendingHelp, pickupWarning, pendingUnavailable, runEffect, draftMode, draftsOnly, destinationIssue, grantIssue, laneOptions, localExpiry, newGrant, noAccess, pausedLane, planningSettings, selectLane, unchanged, type DraftGrant } from "../../../../packages/product-ui/src/schedule-drafts";
import { projectChoices, type Workspace } from "../../../../packages/product-ui/src/schedule-workspace";
import { SettingsOptionMenu } from "../../renderer/components/settings/SettingsOptionMenu";
import { Button } from "../../renderer/components/ui/button";
import { Input } from "../../renderer/components/ui/input";
import { Switch } from "../../renderer/components/ui/switch";
import type { RemoteHost } from "../../renderer/lib/remote-hosts";
import { useDraftLanes, type Capabilities } from "./automation-queries";
import { control, field } from "./AutomationSchedule";

export function useDraftAccess(host: RemoteHost, caps: Capabilities | undefined, owner: Workspace, grant?: DraftGrant) {
	const destination = grant && destinationIssue(caps, owner, grant);
	const lanes = useDraftLanes(host, !destination && grant ? grant.projectId : undefined);
	const options = laneOptions(lanes.data?.lanes ?? [], grant?.projectId ?? "");
	const issue = grant && (destination || (lanes.error ? lanes.error.message : grantIssue(caps, owner, grant, lanes.data?.lanes)));
	const paused = options.find(l => l.value === grant?.laneId)?.paused;
	async function recheck(fresh?: Capabilities, replay?: DraftGrant) {
		if (!grant) return;
		const current = await lanes.refetch();
		return current.error?.message || grantIssue(fresh, owner, grant, current.data?.lanes, replay);
	}
	return { issue, paused, options, recheck, checking: lanes.isFetching, refresh: lanes.refetch };
}

export function PendingSwitch({ on, disabled, change, saved }: {
	on: boolean; disabled: boolean; change: (on: boolean) => void; saved?: DraftGrant;
}) {
	return <>
		<div className="flex items-center justify-between gap-3">
			<div>{pendingLabel}<p className="text-xs text-muted-foreground">{saved ? "Saved setting · " + draftMode(saved) : pendingHelp}</p></div>
			<Switch aria-label={pendingLabel} checked={on} disabled={disabled} onCheckedChange={change} />
		</div>
		{on && <p className="rounded-md bg-warning/10 p-3 text-warning">{pickupWarning}</p>}
		{saved && <p className="text-xs text-muted-foreground">{runEffect}</p>}
	</>;
}

export function DraftSettings({ caps, owner, grant, access, change, agent, recipient, policy, model, effort, disabled }: {
	caps: Capabilities; owner: Workspace; grant?: DraftGrant; access: ReturnType<typeof useDraftAccess>;
	change: (grant?: DraftGrant) => void; agent: string; recipient: string; policy: string; model?: string; effort?: string; disabled: boolean;
}) {
	const hostId = caps.draftGrantHostId;
	if (!hostId && !grant) return null;
	const supported = pendingSupported(caps, grant);
	const projects = projectChoices(caps);
	const update = (patch: Partial<DraftGrant>) => grant && change({ ...draftsOnly(grant), ...patch });
	return <fieldset className="min-w-0 space-y-3 border-t pt-4">
		<legend className="font-semibold">Work items</legend>
		<div className="flex items-center justify-between gap-3">
			<div>Create work items<p className="text-xs text-muted-foreground">{draftMode(grant)}</p></div>
			<Switch aria-label="Create work items" checked={!!grant} disabled={disabled || !hostId}
				onCheckedChange={on => change(on && hostId ? newGrant(hostId, owner) : undefined)} />
		</div>
		{!grant ? <p className="text-muted-foreground">{noAccess}</p> : <>
			{owner ? <p>Project · {owner}</p> : <div className={field}>Destination project
				<SettingsOptionMenu aria-label="Destination project" triggerClassName={control} searchable disabled={disabled}
					options={projects} value={grant.projectId} placeholder={grant.projectId ? grant.projectId + " · Unavailable" : "Choose a project"}
					onChange={projectId => update({ projectId, laneId: "", lead: {} })} />
			</div>}
			{grant.projectId && <div className={field}>Destination lane
				<SettingsOptionMenu aria-label="Destination lane" triggerClassName={control} options={access.options}
					value={grant.laneId} disabled={disabled || !access.options.length}
					placeholder={grant.laneId ? grant.laneId + " · Unavailable" : "Choose a lane"}
					onChange={id => update(selectLane(id, agent, model, effort))} />
			</div>}
			{access.issue && <div role="alert" className="rounded-md bg-warning/10 p-3 text-warning">{access.issue}
				{grant.projectId && <Button variant="quiet" disabled={access.checking} onClick={() => void access.refresh()}>Refresh lanes</Button>}
			</div>}
			{access.paused && <p className="text-warning">{pausedLane}</p>}
			<div className="grid gap-3 @lg:grid-cols-2">
				<label className={field}>Drafts per run including retries
					<Input type="number" className={control} min={1} max={10} value={grant.maxDrafts || ""}
						onChange={e => update({ maxDrafts: Number(e.target.value) })} />
				</label>
				<label className={field}>Expires (local time)
					<Input type="datetime-local" className={control} value={localExpiry(grant.expiresAt)}
						onChange={e => update({ expiresAt: e.target.value ? new Date(e.target.value).toISOString() : "" })} />
				</label>
			</div>
			{(caps.markPending !== undefined || grant.markPending) && <>
				<p>AO agent · {recipient}<br />Tool approval policy · {policy}</p>
				<PendingSwitch on={supported && !!grant.markPending} disabled={disabled || !supported || !grant.markPending && !!access.issue}
					change={markPending => update({ markPending })} />
				{!supported && <p className="text-warning">{pendingUnavailable}</p>}
			</>}
			{grant.laneId && <div><strong>{planningSettings(grant.lead)}</strong>
				<p className="text-xs text-muted-foreground">Publishing, Auto Review and Auto Merge off</p></div>}
			<p className="rounded-md bg-interactive-active p-3">{!grant.markPending && "Drafts await human approval."} {unchanged}</p>
		</>}
	</fieldset>;
}
