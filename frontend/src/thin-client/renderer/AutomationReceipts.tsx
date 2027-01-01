import { createContext, useContext, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { queueWait, changedDraft, currentDraft, deletedDraft, type Receipt } from "../../../../packages/product-ui/src/schedule-drafts";
import { useQueryClient } from "@tanstack/react-query";
import { ChevronRight, ListChecks } from "../../renderer/components/app-icons";
import { Button } from "../../renderer/components/ui/button";
import { useBackNavigation } from "../../renderer/lib/back-navigation";
import type { RemoteHost } from "../../renderer/lib/remote-hosts";
import { currentConnection, useDraftItem, useDraftLanes } from "./automation-queries";
import { WorkQueue } from "./WorkQueue";

type Target = { projectId: string; id: string; createdAt: string };
const OpenProposal = createContext<(item: Target, source: HTMLButtonElement) => void>(() => {});

// Keep the run, its scroll position and the exact receipt button mounted
// underneath the existing queue editor, even for a No repository run.
export function ProposalNavigation({ host, children }: { host: RemoteHost; children: ReactNode }) {
	const [target, open] = useState<{ item: Target; revision?: number }>();
	const source = useRef<HTMLButtonElement>(null);
	const cache = useQueryClient();
	const close = () => {
		open(undefined);
		if (target && target.revision === host.revision && currentConnection(host)) {
			const { projectId, id: itemId } = target.item;
			void cache.invalidateQueries({ queryKey: ["automations", host.hostId, host.url, host.revision, { projectId, itemId }] });
		}
	};
	useBackNavigation(!!target, close, 10);
	useLayoutEffect(() => {
		if (target && (host.status !== "connected" || host.revision !== target.revision)) open(undefined);
		if (!target && source.current) {
			source.current.focus({ preventScroll: true });
			source.current = null;
		}
	}, [target, host.status, host.revision]);
	return <OpenProposal value={(item, button) => {
		if (!currentConnection(host)) return;
		source.current = button;
		open({ item, revision: host.revision });
	}}>
		<div className={target ? "hidden" : "contents"}>{children}</div>
		{target && host.status === "connected" && host.revision === target.revision &&
			<WorkQueue embedded hostId={host.hostId} projectId={target.item.projectId} initialItemId={target.item.id}
				initialCreatedAt={target.item.createdAt} returnToSource={close} />}
	</OpenProposal>;
}

export function Proposal({ host, receipt, current }: { host: RemoteHost; receipt: Receipt; current: boolean }) {
	const open = useContext(OpenProposal);
	const query = useDraftItem(host, receipt.projectId, receipt.itemId, current);
	const item = query.data;
	const status = item && currentDraft(receipt, item);
	const queue = useDraftLanes(host, current && status && item && queueWait(item) ? receipt.projectId : undefined);
	if (!current || host.status !== "connected") return <p>Refresh the run to check the current work item.</p>;
	if (query.error) return <p role="alert">{query.error.message} <Button variant="quiet" onClick={() => void query.refetch()}>Retry item</Button></p>;
	if (item === null) return <p className="rounded-md bg-warning/10 p-3 text-warning">{deletedDraft}</p>;
	if (!item) return <p role="status">Checking work item…</p>;
	const changed = changedDraft(receipt, item);
	const wait = queueWait(item, queue.isError || queue.isFetching ? undefined : queue.data?.running);
	if (!status) return <p role="alert">Couldn’t verify this item’s origin.</p>;
	return <>
		{!query.isFetching && wait && <p className="rounded-md bg-interactive-active p-3">{wait}</p>}
		{!query.isFetching && changed && <p className="text-warning">{changed}</p>}
		<Button variant="ghost" className="h-auto w-full justify-start py-3 text-left whitespace-normal"
			aria-disabled={query.isFetching} onClick={e => { if (!query.isFetching) open(item, e.currentTarget); }}>
			<ListChecks /><span className="min-w-0 flex-1">{item.title || item.id}
				<span className="block text-xs text-muted-foreground">{status}</span>
				<span className="text-primary">Open work item</span></span><ChevronRight />
		</Button>
	</>;
}
