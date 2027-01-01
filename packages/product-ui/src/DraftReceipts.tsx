import type { ReactNode } from "react";
import { pendingLabel, attributed, planningSettings, type Receipt, type Source } from "./schedule-drafts";

export function DraftReceipts<T extends Receipt>({ detail, hostId, children }: {
	hostId?: string;
	detail: Source & { drafts?: T[] }; children: (receipt: T) => ReactNode;
}) {
	const drafts = detail.drafts;
	if (!Array.isArray(drafts) || !drafts.length) return null;
	const verified = drafts.slice(0, 10).filter(receipt => receipt && attributed(receipt, detail, hostId));
	const grant = detail.settings?.draftGrant;
	return <>
		{verified.length !== drafts.length && <p role="alert">Couldn’t verify a draft receipt against the original run.</p>}
		{grant && verified.length > 0 && <>
			<h3>{verified.length} {verified.length === 1 ? "draft" : "drafts"} created</h3>
			<p>Run {detail.run.id} · {grant.projectId} · Lane {grant.laneId}</p>
			{detail.run.releasedFrom == null && !detail.run.automationOrigin && detail.run.markPendingOverride != null &&
				<p>One-run permission · {detail.run.markPendingOverride ? pendingLabel : "Drafts only"}</p>}
			<small>{planningSettings(grant.lead)} · Publishing, Auto Review and Auto Merge off at creation</small>
			{verified.map(receipt => <div className="space-y-1" key={receipt.itemId}>
				<p>Created as draft · {receipt.itemId}</p>
				<small>{new Date(receipt.createdAt).toLocaleString()}</small>
				{receipt.markedPendingAt && Number.isFinite(Date.parse(receipt.markedPendingAt)) &&
					<p><strong>Moved to Pending</strong> · Approved by run {receipt.runId} · {new Date(receipt.markedPendingAt).toLocaleString()}</p>}
				{receipt.changedDraftRefusedAt && Number.isFinite(Date.parse(receipt.changedDraftRefusedAt)) &&
					<div role="note"><strong>Approval refused · Stayed a draft</strong>
						<p>The draft had changed since this run created it.</p>
						<small>{new Date(receipt.changedDraftRefusedAt).toLocaleString()}</small></div>}
				{children(receipt)}
			</div>)}
		</>}
	</>;
}
