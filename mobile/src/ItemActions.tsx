import { useState } from "react";
import { CheckIcon, ChevronIcon } from "../../packages/product-ui/src/icons";
import { eligibility, itemTitle, type Item, type Queue } from "./queue";
import { placement, sameItem, type ItemChange } from "./queueActions";
import { consequence } from "./queueItemForm";
import { Confirmation, Sheet } from "./Surface";
import { useQueue } from "./useQueue";
import { Choice } from "./WorkFields";

type Move = Omit<Extract<ItemChange, { kind: "move" }>, "snapshot"> & { view: Queue };
type Request = Move | Exclude<ItemChange, { kind: "move" }>;

export function ItemActions({ item, view, stale, review }: {
	item: Item; view: Queue; stale: boolean; review: () => void;
}) {
	const { ready, submit } = useQueue()!;
	const [request, ask] = useState<Request>();
	const disabled = !ready || stale;
	const close = () => ask(undefined);
	const send = (change: ItemChange) => { close(); void submit(change); };
	const { editable } = eligibility(item);
	const { pending, index, partial } = placement(view, item, item.laneId);
	const next = pending[index + 1];
	const followup = item.state === "completed" && view.items.some(i => i.id === item.id &&
		i.revision === item.revision && i.canCancelFollowup);
	const cancel = followup || item.state === "in_progress" && !item.cancelRequested;
	const blocked = !!item.dependents?.length;
	const changed = request && (!sameItem(request.item, item) || request.kind === "cancel" && !cancel ||
		request.kind === "move" && JSON.stringify(request.item.dependencies) !== JSON.stringify(item.dependencies));
	function move(beforeId?: string, afterId?: string) {
		ask({ kind: "move", item, view, laneId: item.laneId, beforeId, afterId });
	}
	return <>
		{editable && <section className="item-actions" data-anchor="item-actions">
			{item.draft ? <button disabled={disabled} onClick={review}><CheckIcon />Review &amp; approve</button> :
				<button className="secondary" disabled={disabled} onClick={() => ask({ kind: "draft", item })}>Return to draft</button>}
			<div className="move-buttons">
				<button className="secondary" disabled={disabled || index <= 0} onClick={() => move(pending[index - 1].id)}>
					<ChevronIcon direction="up" />Move up</button>
				<button className="secondary" disabled={disabled || index < 0 || !next || partial && !pending[index + 2]}
					onClick={() => move(pending[index + 2]?.id, next.id)}><ChevronIcon direction="down" />Move down</button>
				<button className="secondary" disabled={disabled} onClick={() => move()}>Move</button>
			</div>
			{partial && <small>Only loaded neighbours are available. Use Move for the end of a lane.</small>}
			{blocked && <small className="queue-alert">Before deleting, open each item under Dependent work and remove this prerequisite.</small>}
			<button className="danger" disabled={disabled || blocked} onClick={() => ask({ kind: "remove", item })}>Delete work item</button>
		</section>}
		{cancel && <button className="secondary" disabled={disabled} onClick={() => ask({ kind: "cancel", item })}>
			{followup ? "Cancel follow-up" : "Cancel work"}</button>}
		{item.state === "in_progress" && item.cancelRequested &&
			<p role="status">Stopping the team. The host keeps this slot occupied until shutdown is confirmed.</p>}
		{request && request.kind !== "move" && <Confirmation
			title={request.kind === "draft" ? "Return to draft?" : request.kind === "remove" ? "Delete work item?" :
				followup ? "Cancel follow-up?" : "Cancel running work?"}
			cancel={close} cancelLabel={request.kind === "cancel" ? "Go back" : "Cancel"} disabled={disabled || changed || request.kind === "remove" && blocked}
			confirmLabel={request.kind === "draft" ? "Return to draft" : request.kind === "remove" ? "Delete item" :
				followup ? "Cancel follow-up" : "Cancel work"}
			confirm={() => send(request)}>
			<strong>{itemTitle(request.item)}</strong> · Revision {request.item.revision}
			<span className="queue-team">{request.kind === "draft" ? "Keep the brief and settings. A person must approve it again before it can start." :
				request.kind === "remove" ? "Permanently remove this item and its saved files. This cannot be undone." :
				<>Stop the lead{request.item.leadSessionId && " " + request.item.leadSessionId}, task agents and reviewers. History stays available.
					{followup ? " The previous successful outcome stays recorded." :
						" Dependent work stays blocked. Other eligible work can start when shutdown is confirmed."}</>}</span>
			{(changed || request.kind === "remove" && blocked) && <span role="alert">Work changed. Close and review again.</span>}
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
	const { pending, lane, snapshot } = placement(view, item, laneId);
	const stale = changed || !lane || snapshot !== placement(current, item, laneId).snapshot;
	const target = pending.find(i => i.id === beforeId);
	const effect = consequence(view, { laneId, dependencyIds: item.dependencyIds ?? item.dependencies?.map(d => d.id) ?? [],
		parallelisable: !!item.parallelisable }, item);
	return <Sheet title="Move work item" close={close} small actions={
		<button disabled={disabled || stale} onClick={() => send({ kind: "move", item, laneId, beforeId, afterId, snapshot })}>Move item</button>}>
		<strong>{itemTitle(item)}</strong>
		<Choice label="Destination lane" rows={view.lanes.map(l => [l.id, l.name + (l.paused ? " · Paused" : "")])} value={laneId}
			change={id => update({ kind: "move", item, view, laneId: id })} />
		<Choice label="Place before" value={beforeId ?? ""} change={id => update({ kind: "move", item, view, laneId, beforeId: id || undefined })}
			rows={[["", "End of lane"], ...pending.filter(i => i.id !== item.id).map((i): [string, string] => [i.id, itemTitle(i) + " · " + i.id])]} />
		<p>{lane?.name} · {target ? "Before " + itemTitle(target) : "End of lane"}. Active work stays first.</p>
		<p>{item.draft ? "This item stays in Draft." : effect + " Other eligible work may also start."}</p>
		{stale && <p role="alert">Work or lane order changed. Close and choose a position again.</p>}
	</Sheet>;
}
