import type { ReactNode } from "react";
import { attributed, planningSettings, type Receipt, type Source } from "./schedule-drafts";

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
			<small>{planningSettings(grant.lead)} · Publishing, Auto Review and Auto Merge off at creation</small>
			{verified.map(receipt => <div className="space-y-1" key={receipt.itemId}>
				<p>Created as draft · {receipt.itemId}</p>
				<small>{new Date(receipt.createdAt).toLocaleString()}</small>
				{children(receipt)}
			</div>)}
		</>}
	</>;
}
