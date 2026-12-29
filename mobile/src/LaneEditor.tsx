import { Pull } from "./Pull";
import { useState } from "react";
import { PlusIcon } from "../../packages/product-ui/src/icons";
import { useView } from "./Workspace";
import { TextField } from "./WorkFields";
import { Confirmation, Sheet } from "./Surface";
import { QueryState } from "./TaskList";
import { useQueue } from "./useQueue";
import { deletionBlock, laneError, laneState, type Lane } from "./queue";
import { sameLane } from "./queueActions";

interface Draft { lane?: Lane; name: string; limit: string }

export function useLaneEditor() {
	const { project, clear } = useQueue()!;
	const scope = { project, form: "lanes" };
	const [draft, set] = useView<Draft | undefined>(scope, "lane", undefined);
	const [manage, show] = useView(scope, "manage", false);
	function edit(lane?: Lane) {
		clear();
		set({ lane, name: lane?.name ?? "", limit: String(lane?.maxConcurrency ?? 2) });
	}
	return { draft, set, manage, show, edit };
}

export function QueueFeedback() {
	const { busy, result } = useQueue()!;
	if (busy) return <p role="status">Checking with host…</p>;
	return result && <p role={result.ok ? "status" : "alert"}>{result.message}</p>;
}

export function LaneSheets({ create }: { create: (lane: string) => void }) {
	const { manage, show, draft, edit, set } = useLaneEditor();
	const { query, state, project, view, ready, busy, submit, refresh, result, clear, client, incompatible } = useQueue()!;
	const [deleting, confirm] = useState(false);
	const manager = manage && <Sheet title="Manage lanes" close={() => show(false)}
		tools={<button className="ghost" aria-label="New lane" disabled={!view || view.lanes.length >= 16} onClick={() => edit()}><PlusIcon /></button>}>
		<p>Lanes run independently. Pause to prevent new starts while active work continues.</p>
		{view?.hasMore && <small>Counts cover listed work only.</small>}
		<Pull name="lanes" read={query.refreshIfIdle} />
		{state?.lanes.map(({ lane, items, active }) => <div className="queue-bar managed-lane" key={lane.id}>
			<button className="task-row" onClick={() => edit(lane)}>
				<span><strong>{lane.name}</strong><small>{lane.paused && "Paused · "}{items.length === 1 ? "1 item" : items.length + " items"} · {active.length} / {lane.maxConcurrency} active</small></span>
			</button>
			<button className="ghost" disabled={incompatible} aria-label={"New draft in " + lane.name} onClick={() => create(lane.id)}><PlusIcon /></button>
		</div>)}
		{view && view.lanes.length >= 16 && <small>Maximum of 16 lanes reached.</small>}
		{!draft && <QueueFeedback />}
	</Sheet>;
	if (!draft) return manager;
	const { lane, name, limit } = draft;
	const current = lane && view?.lanes.find(l => l.id === lane.id && l.projectId === lane.projectId && l.createdAt === lane.createdAt);
	const review = result?.laneReview;
	const changed = lane && view && (!sameLane(current, lane) || !!review);
	const unsupported = lane && (client?.laneUpdatesUnavailable || !lane.createdAt);
	const dirty = name !== (lane?.name ?? "") || limit !== String(lane?.maxConcurrency ?? 2);
	const scope = { project, form: "lane", instance: lane?.id };
	const error = view && laneError(view, name.trim(), limit, lane?.id);
	const block = current && view && deletionBlock(view, current);
	const disabled = !ready || !!changed;
	const attempted = review?.edit;
	const proposedPause = attempted && "paused" in attempted ? attempted.paused : current?.paused;
	const matched = current && attempted && ("paused" in attempted ? current.paused === attempted.paused :
		current.name === attempted.name && current.maxConcurrency === attempted.maxConcurrency);
	function reviewAgain(host: Lane) {
		clear();
		// Keep only fields the user edited. Untouched fields follow the new comparison.
		set({ lane: host, name: name === lane?.name ? host.name : name,
			limit: limit === String(lane?.maxConcurrency) ? String(host.maxConcurrency) : limit });
	}
	function close() {
		if (!busy) { confirm(false); set(undefined); }
	}
	return <>{manager}
		<Sheet title={lane ? "Edit lane" : "New lane"} close={close} dirty={!busy && dirty}
			actions={changed ? current && <>
				<button className="secondary" disabled={!ready} onClick={() => edit(current)}>Reload host</button>
				<button disabled={!ready || !!unsupported} onClick={() => reviewAgain(current)}>Review again</button>
			</> : <button disabled={disabled || !!unsupported || !!error || !dirty} onClick={async () => {
				const values = { name: name.trim(), limit };
				if (view && await submit(lane ? { kind: "save", lane, view, ...values } : { kind: "create", ...values })) close();
			}}>{lane ? "Save changes" : "Create lane"}</button>}>
			<QueryState query={query} name="lanes" />
			{unsupported ? <p role="alert">Update AO on the host to edit or pause lanes safely. You can still browse the queue.</p> :
				!changed && <QueueFeedback />}
			{query.error && <button className="secondary" onClick={refresh}>Retry lanes</button>}
			{changed && <section className="lane-comparison">
				<strong role="alert">{!current ? "Lane deleted on the host" : review?.uncertain ?
					"Lane update could not be confirmed" : "Lane changed on the host"}</strong>
				{!current ? <p>“{lane.name}” no longer exists. You can copy your input below.</p> : <>
					<p>{!ready ? "Waiting for the latest host values…" : review?.uncertain ?
						(matched ? "The host now matches your change." : "Check the host values before trying again.") :
						"Your changes haven’t been applied."}</p>
					<div className="lane-values">
						<div><small>{ready ? "Current on host" : "Last known on host"}</small><strong>{current.name}</strong>
							Max {current.maxConcurrency} · {current.paused ? "Paused" : "Open"}</div>
						<div><small>Your edit</small><strong>{name || "No name"}</strong>
							Max {limit || "—"} · {proposedPause ? "Paused" : "Open"}</div>
					</div>
					<small>Reload host replaces your input. Review again keeps edited fields without saving.</small>
				</>}
			</section>}
			{!changed && current && view && <p>Host · {current.name} · Max {current.maxConcurrency} · {current.paused ? "Paused" : "Open"} · {laneState(view, current).active.length} active</p>}
			<fieldset className="lane-fields" disabled={busy}>
				<TextField scope={scope} label="Lane name" value={name} change={name => set({ ...draft, name })} maxLength={120} />
				<TextField scope={scope} label="Max concurrency" numeric value={limit} change={limit => set({ ...draft, limit })} maxLength={6} placeholder="1–100" />
			</fieldset>
			<small>1–100 active items. Parallel work can overlap up to this limit. Lowering it leaves active work running.</small>
			{dirty && error && <p role="alert">{error}</p>}
			{lane && !changed && <>
				<button className="secondary" disabled={disabled || !!unsupported || dirty} onClick={async () => {
					if (view && await submit({ kind: "pause", lane, view })) close();
				}}>{lane.paused ? "Resume lane" : "Pause lane"}</button>
				<small>Pausing stops new starts. Active work continues. The lane stays paused across queue restarts.</small>
				<button className="danger" disabled={disabled || !!block || dirty} onClick={() => confirm(true)}>Delete lane</button>
				{block && <small>{block}</small>}
				{dirty && <small>Save or discard edits before other actions.</small>}
			</>}
			{lane && deleting && <Confirmation title={"Delete " + lane.name + "?"} cancel={() => confirm(false)}
				disabled={disabled || !!block} confirmLabel="Delete lane" confirm={async () => {
					confirm(false);
					if (await submit({ kind: "delete", lane })) close();
				}}>Remove this empty lane. Completed and cancelled work stays in History.{block && " " + block}{changed && " The lane changed. Review it again."}</Confirmation>}
		</Sheet>
	</>;
}
