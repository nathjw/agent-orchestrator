import { ArrowDown, ArrowUp, Move, Pencil, RotateCw, Square, Trash2 } from "lucide-react";
import { useState } from "react";
import { HeaderOptions } from "./Header";
import { eligibility, itemTitle, type Item, type Queue } from "./queue";
import { canCancelFollowup, placement, sameRequest, type ItemChange, type RemoveItem } from "./queueActions";
import { consequence } from "./queueItemForm";
import { Confirmation, Sheet } from "./Surface";
import { useQueue } from "./useQueue";
import { Choice } from "./WorkFields";

type Move = Omit<Extract<ItemChange, { kind: "move" }>, "snapshot"> & { view: Queue };
type Request = Move | Exclude<ItemChange, { kind: "move" }>;

export function ItemActions({ item, view, stale, remove }: {
	item: Item; view: Queue; stale: boolean; remove: (change: RemoveItem) => void;
}) {
	const { ready, submit, busy, incompatible } = useQueue()!;
	const [request, ask] = useState<Request>();
	const unavailable = busy ? "Another queue change is in progress." :
		incompatible ? "Update AO on the host to change the queue." :
		stale ? "Review the latest item and any phone edits first." :
		!ready ? "Reconnect or refresh the queue first." : undefined;
	const disabled = !!unavailable;
	const close = () => ask(undefined);
	function send(change: ItemChange) {
		close();
		if (change.kind === "remove") remove(change);
		else void submit(change);
	}
	const { editable, retry } = eligibility(item);
	const { pending, index, partial } = placement(view, item, item.laneId);
	const next = pending[index + 1];
	const followup = canCancelFollowup(item, view);
	const cancel = followup || item.state === "in_progress" && !item.cancelRequested;
	const blocked = !!item.dependents?.length;
	const changed = request && (!sameRequest(request.item, item) || request.kind === "cancel" && !cancel ||
		request.kind === "retry" && !retry);
	function move(beforeId?: string, afterId?: string) {
		ask({ kind: "move", item, view, laneId: item.laneId, beforeId, afterId });
	}
	function option(label: string, run: () => void, reason?: string) {
		const why = reason || unavailable;
		const Icon = label === "Move up" ? ArrowUp : label === "Move down" ? ArrowDown : label.startsWith("Move") ? Move :
			label === "Retry" ? RotateCw : label === "Delete work item" ? Trash2 : label === "Return to draft" ? Pencil : Square;
		return <button className={"ghost" + (label === "Delete work item" ? " danger" : "")} aria-label={label}
			disabled={!!why} aria-description={why} onClick={run}>
			<Icon /><span>{label}{why && <small>{why}</small>}</span>
		</button>;
	}
	const missing = "Position unavailable. Refresh the queue or choose a destination.";
	const cancellingFollowup = request?.kind === "cancel" && request.item.state === "completed";
	return <>
		<HeaderOptions more>
			{editable && <>
				{option("Move up", () => move(pending[index - 1].id), index < 0 ? missing :
					index === 0 ? "Already first in this lane." : undefined)}
				{option("Move down", () => move(pending[index + 2]?.id, next.id), index < 0 || partial && !pending[index + 2] ?
					missing : !next ? "Already last in this lane." : undefined)}
				{option("Move to lane or position", () => move())}
				{!item.draft && option("Return to draft", () => ask({ kind: "draft", item, view }))}
			</>}
			{retry && option("Retry", () => ask({ kind: "retry", item, view }))}
			{cancel && option(followup ? "Cancel follow-up" : "Cancel work", () => ask({ kind: "cancel", item, view }))}
			{editable && option("Delete work item", () => ask({ kind: "remove", item, view }), blocked ?
				"Open Dependent work and remove this prerequisite from each linked item first." : undefined)}
		</HeaderOptions>
		{item.state === "in_progress" && item.cancelRequested &&
			<p role="status">Stopping the team. The host keeps this slot occupied until shutdown is confirmed.</p>}
		{request && request.kind !== "move" && <Confirmation
			title={request.kind === "retry" ? "Retry this operation?" : request.kind === "draft" ? "Return to draft?" : request.kind === "remove" ? "Delete work item?" :
				cancellingFollowup ? "Cancel follow-up?" : "Cancel running work?"}
			cancel={close} cancelLabel={request.kind === "cancel" ? "Go back" : "Cancel"} disabled={disabled || changed || request.kind === "remove" && blocked}
			confirmLabel={request.kind === "retry" ? "Retry" : request.kind === "draft" ? "Return to draft" : request.kind === "remove" ? "Delete item" :
				cancellingFollowup ? "Cancel follow-up" : "Cancel work"}
			confirm={() => send(request)}>
			<strong>{itemTitle(request.item)}</strong> · Revision {request.item.revision}
			<span className="queue-team">{request.kind === "retry" ? "Ask the host to retry. This can restart work or continue shutdown." :
				request.kind === "draft" ? "Keep the brief and settings. A person must approve it again before it can start." :
				request.kind === "remove" ? "Permanently remove this item and its saved files. This cannot be undone." :
				<>Stop the lead{request.item.leadSessionId && " " + request.item.leadSessionId}, task agents and reviewers. History stays available.
					{cancellingFollowup ? " The previous successful outcome stays recorded." :
						" Dependent work stays blocked. Other eligible work can start when shutdown is confirmed."}</>}</span>
			{(changed || request.kind === "remove" && blocked || unavailable) && <span role="alert" className="queue-team">
				{unavailable || "Work changed. Close and review again."}</span>}
		</Confirmation>}
		{request?.kind === "move" && <MoveSheet request={request} current={view} disabled={disabled} changed={!!changed}
			update={ask} close={close} send={send} />}
	</>;
}

function MoveSheet({ request, current, changed, disabled, update, close, send }: {
	request: Move; current: Queue; changed: boolean; disabled: boolean;
	update: (request: Move) => void; close: () => void; send: (change: ItemChange) => void;
}) {
	const { item, view, laneId, beforeId, afterId } = request;
	const { pending, lane, snapshot, partial } = placement(view, item, laneId);
	const stale = changed || !lane || snapshot !== placement(current, item, laneId).snapshot;
	const target = pending.find(i => i.id === beforeId);
	const effect = consequence(view, { laneId, dependencyIds: item.dependencyIds ?? item.dependencies?.map(d => d.id) ?? [],
		parallelisable: !!item.parallelisable }, item);
	return <Sheet title="Move work item" close={close} small actions={
		<button disabled={disabled || stale} onClick={() => send({ kind: "move", item, laneId, beforeId, afterId, snapshot })}>Move item</button>}>
		<strong>{itemTitle(item)} · Revision {item.revision}</strong>
		{partial && <small>Only loaded positions are listed. End of lane includes unlisted work.</small>}
		<Choice label="Destination lane" rows={view.lanes.map(l => [l.id, l.name + (l.paused ? " · Paused" : "")])} value={laneId}
			change={id => update({ kind: "move", item, view, laneId: id })} />
		<Choice label="Place before" value={beforeId ?? ""} change={id => update({ kind: "move", item, view, laneId, beforeId: id || undefined })}
			rows={[["", "End of lane"], ...pending.filter(i => i.id !== item.id).map((i): [string, string] => [i.id, itemTitle(i) + " · " + i.id])]} />
		<p>{lane?.name} · {target ? "Before " + itemTitle(target) : "End of lane"}. Active work stays first.</p>
		<p>{item.draft ? "This item stays in Draft." : effect + " Other eligible work may also start."}</p>
		{stale && <p role="alert">Work or lane order changed. Close and choose a position again.</p>}
	</Sheet>;
}
