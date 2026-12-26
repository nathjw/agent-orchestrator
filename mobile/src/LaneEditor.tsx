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

export function LaneSheets() {
	const { manage, show, draft, edit, set } = useLaneEditor();
	const { query, state, project, view, ready, busy, submit, refresh } = useQueue()!;
	const [deleting, confirm] = useState(false);
	const manager = manage && <Sheet title="Manage lanes" close={() => show(false)}
		actions={<button disabled={!view || view.lanes.length >= 16} onClick={() => edit()}><PlusIcon />New lane</button>}>
		<p>Lanes run independently. Pause to prevent new starts while active work continues.</p>
		{state?.lanes.map(({ lane, items, active }) => <button key={lane.id} className="task-row" onClick={() => edit(lane)}>
			<span><strong>{lane.name}</strong><small>{lane.paused && "Paused · "}{items.length} items · {active.length} / {lane.maxConcurrency} active</small></span>
		</button>)}
		{view && view.lanes.length >= 16 && <small>Maximum of 16 lanes reached.</small>}
		{!draft && <QueueFeedback />}
	</Sheet>;
	if (!draft) return manager;
	const { lane, name, limit } = draft;
	const current = view?.lanes.find(l => l.id === lane?.id);
	const changed = !!lane && !!view && !sameLane(current, lane);
	const dirty = name !== (lane?.name ?? "") || limit !== String(lane?.maxConcurrency ?? 2);
	const scope = { project, form: "lane", instance: lane?.id };
	const error = view && laneError(view, name.trim(), limit, lane?.id);
	const block = current && view && deletionBlock(view, current);
	const disabled = !ready || changed;
	function close() {
		if (!busy) { confirm(false); set(undefined); }
	}
	return <>{manager}
		<Sheet title={lane ? "Edit lane" : "New lane"} close={close} dirty={!busy && dirty}
			actions={<button disabled={disabled || !!error || !dirty} onClick={async () => {
				if (await submit({ kind: "save", lane, name: name.trim(), limit })) close();
			}}>{lane ? "Save changes" : "Create lane"}</button>}>
			<QueryState query={query} name="lanes" />
			<QueueFeedback />
			{query.error && <button className="secondary" onClick={refresh}>Refresh lanes</button>}
			{changed && <p role="alert">{current ? "This lane changed on the host. Your edits are below." : "This lane was removed on the host."}</p>}
			{current && view && <p>Host · {current.name} · Max {current.maxConcurrency} · {current.paused ? "Paused" : "Open"} · {laneState(view, current).active.length} active</p>}
			{changed && current && <button className="secondary" onClick={() => edit(current)}>Reload host values</button>}
			<fieldset className="lane-fields" disabled={busy}>
				<TextField scope={scope} label="Lane name" value={name} change={name => set({ ...draft, name })} maxLength={120} />
				<TextField scope={scope} label="Max concurrency" numeric value={limit} change={limit => set({ ...draft, limit })} maxLength={6} placeholder="1–100" />
			</fieldset>
			<small>1–100 active items. Parallel work can overlap up to this limit. Lowering it leaves active work running.</small>
			{dirty && error && <p role="alert">{error}</p>}
			{lane && <>
				<button className="secondary" disabled={disabled || dirty} onClick={async () => {
					if (await submit({ kind: "pause", lane })) close();
				}}>{lane.paused ? "Resume lane" : "Pause lane"}</button>
				<small>Pausing stops new starts. Active work continues. The lane stays paused across queue restarts.</small>
				<button className="danger" disabled={disabled || !!block || dirty} onClick={() => confirm(true)}>Delete lane</button>
				{block && <small>{block}</small>}
				{dirty && <small>Save or discard edits before other actions.</small>}
				{deleting && <Confirmation title={"Delete " + lane.name + "?"} cancel={() => confirm(false)}
					disabled={disabled || !!block} confirmLabel="Delete lane" confirm={async () => {
						confirm(false);
						if (await submit({ kind: "delete", lane })) close();
					}}>Remove this empty lane. Completed and cancelled work stays in History.{block && " " + block}{changed && " The lane changed. Review it again."}</Confirmation>}
			</>}
		</Sheet>
	</>;
}
