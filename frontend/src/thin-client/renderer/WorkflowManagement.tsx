import { useMutation, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useLayoutEffect, useRef, useState } from "react";
import type { components } from "../../api/schema";
import { Archive, Pencil, RotateCcw, Trash2, X } from "../../renderer/components/app-icons";
import { Button } from "../../renderer/components/ui/button";
import { WorkflowDetails, type Details } from "../../renderer/components/WorkflowDetails";
import { apiErrorException } from "../../renderer/lib/api-error-exception";
import { useBackNavigation } from "../../renderer/lib/back-navigation";
import { clientForSessionHost } from "../../renderer/lib/host-clients";
import { draftKey, familyOf, workflowName, type Catalogue, type WorkflowDocument } from "../../renderer/lib/workflow-definitions";
import { dirty, isRecord, projection, type Fields } from "../../renderer/lib/workflow-session";
import { readWorkItemDefaults } from "./work-item-defaults";
import { useWorkQueueDraftStore, workQueueDraftKey } from "./work-queue-drafts";

type Request = components["schemas"]["WorkflowLibraryRequest"];
type Action = Request["action"] | "discard";
type PendingDetails = { generation: number; original: Details; value: Details };
const labels = {
	details: "Save details", archive: "Archive workflow", restore: "Restore workflow",
	deletePermanently: "Delete permanently", deleteDraft: "Delete draft", discard: "Discard local changes",
};

function unsaved(doc: WorkflowDocument) {
	return !!doc.localId && (!("past" in doc) || dirty(doc) || !!doc.conflict);
}

// The host cannot see this window's buffers. Raw YAML needs a successful
// host parse before we can rule out a reference.
function localBlocker(cache: QueryClient, host: string, project: string, local: WorkflowDocument[], ref: string, queueRef?: string) {
	const family = familyOf(ref);
	const uses = (target?: string) => target && familyOf(target) === family;
	if (uses(queueRef)) return "An unsaved work item in this project's queue uses this workflow.";
	// A mounted task or queue form retains an exact preview query while the
	// library is open. Ignore old previews with no observers.
	const previews = cache.getQueryCache().findAll({ queryKey: ["workflow-preview", host, project] });
	if (previews.some(q => q.getObserversCount() && typeof q.queryKey[3] === "string" && uses(q.queryKey[3])))
		return "An open task or queue form uses this workflow.";
	if (uses(readWorkItemDefaults(host)?.workflowRef)) return "Saved work item defaults on this device use this workflow.";
	function calls(step: Fields): boolean {
		if (typeof step.call === "string" && uses(step.call)) return true;
		return ["steps", "watch", "parallel", "then", "else"].some(key => {
			const items = step[key];
			return Array.isArray(items) && items.some(item => isRecord(item) && calls(item));
		});
	}
	for (const doc of local.filter(unsaved)) {
		const parsed = projection(doc.definition.document);
		if (!parsed) return "Check the YAML in your unsaved drafts first.";
		if (uses(doc.definition.ref) || calls(parsed)) return "An unsaved draft in this window uses this workflow.";
	}
	return undefined;
}

export function WorkflowManagement({ hostId, projectId, connection, catalogue, local, doc, kind, close, register }: {
	register: (handler: (() => () => void) | null) => void;
	hostId: string;
	projectId: string;
	connection?: number;
	catalogue: Catalogue;
	local: WorkflowDocument[];
	doc: WorkflowDocument;
	kind: string;
	close: (notice?: string) => void;
}) {
	const cache = useQueryClient();
	const d = doc.definition;
	const family = d.family;
	const name = workflowName(d.ref, doc.example ? d : { ...d, family: catalogue.definitions.find(item => familyOf(item.ref) === familyOf(d.ref))?.family ?? family });
	const archived = family?.archived;
	const buffer = kind === "Unsaved";
	const supplied = !!doc.example || (!buffer && d.ref.startsWith("ao."));
	const current = catalogue.definitions.find(row => row.ref === d.ref);
	const target = { ref: d.ref, generation: family?.generation ?? 0, revision: d.revision };
	const changed = !buffer && !supplied && (current?.family?.generation !== target.generation ||
		current?.revision !== d.revision || current?.published !== d.published);
	const key = draftKey(hostId, projectId);
	const editKey = ["workflow-details", hostId, projectId, d.ref];
	const savedDetails = { name, description: family?.description ?? "" };
	const [pending, setPending] = useState(() => cache.getQueryData<PendingDetails>(editKey) ??
		{ generation: target.generation, original: savedDetails, value: savedDetails });
	const details = pending.value;
	const staleDetails = pending.generation !== target.generation;
	function remember(next: PendingDetails) {
		setPending(cache.setQueryData<PendingDetails>(editKey, next) ?? next);
	}
	function reapply() {
		// Apply only fields edited here. Preserve unrelated changes on the host.
		remember({ generation: target.generation, original: savedDetails, value: {
			name: details.name === pending.original.name ? savedDetails.name : details.name,
			description: details.description === pending.original.description ? savedDetails.description : details.description,
		} });
	}
	const [mode, setMode] = useState<Exclude<Action, "assess">>();
	const pane = useRef<HTMLElement>(null);
	const editing = mode === "details";
	const hiddenDraft = !buffer && !d.published && local.some(item => unsaved(item) &&
		(item.definition.ref === d.ref || ("saved" in item && item.saved?.ref === d.ref)));
	const queueKey = workQueueDraftKey(hostId, projectId);
	const queueRef = useWorkQueueDraftStore(state => state.drafts[queueKey]?.settings.workflowRef);
	const blocker = archived && d.published ? localBlocker(cache, hostId, projectId, local, d.ref, queueRef) : undefined;
	const catalogueKey = ["workflow-catalogue", hostId, projectId];

	async function post(action: Request["action"]) {
		const { data, error } = await clientForSessionHost(hostId).POST("/api/v1/projects/{projectId}/workflows/manage", {
			params: { path: { projectId } },
			body: { ...target, action, ...(action === "details" && { generation: pending.generation, details }) },
		});
		if (error || !data) throw apiErrorException(error, "Could not confirm the result. Reload to check.");
		return data;
	}

	const assessment = useQuery({
		queryKey: ["workflow-uses", hostId, projectId, connection, target],
		queryFn: () => post("assess"),
		enabled: !supplied && d.published && !changed,
		retry: false, staleTime: 0, gcTime: 0,
	});
	const facts = assessment.data;
	const checking = assessment.isFetching;
	const unknown = assessment.isError || !facts || !!facts.uncertain.length;
	const blocked = !!blocker || unknown || checking || !!facts?.uses.length;
	const write = useMutation({
		mutationKey: ["workflow-management", hostId, projectId, d.ref],
		retry: false, networkMode: "always",
		mutationFn: async (action: Exclude<Action, "assess">) => {
			if (action === "discard") {
				const items = cache.getQueryData<WorkflowDocument[]>(key);
				if (!items?.includes(doc)) throw new Error("Local draft changed. Reopen it to check your edits.");
				cache.setQueryData(key, items.filter(item => item !== doc));
				return;
			}
			try {
				await post(action);
				if (action === "details" && cache.getQueryData(editKey) === pending) cache.removeQueries({ queryKey: editKey, exact: true });
				if (action === "deleteDraft") cache.setQueryData<WorkflowDocument[]>(key, items =>
					items?.filter(item => item.definition.ref !== d.ref || item.definition.revision !== d.revision || unsaved(item)));
			} finally {
				await cache.invalidateQueries({ queryKey: catalogueKey });
			}
		},
	});
	const busy = write.isPending;
	function back() {
		if (busy) return;
		if (mode) {
			setMode(undefined);
			write.reset();
		} else close();
	}
	useBackNavigation(true, back, 82);
	const latestBack = useRef(back);
	useLayoutEffect(() => { latestBack.current = back; });
	useLayoutEffect(() => {
		register(() => () => latestBack.current());
		return () => register(null);
	}, [register]);
	useLayoutEffect(() => {
		const el = pane.current;
		(editing ? el?.querySelector("input") : el)?.focus({ preventScroll: true });
		el?.scrollIntoView?.({ block: "nearest" });
	}, [mode, editing]);
	const conflict = changed && !busy;
	const saved = buffer && "saved" in doc ? doc.saved : undefined;
	const hostCopy = saved && catalogue.definitions.find(row => row.ref === saved.ref);
	const status = buffer ? (saved ? "Unsaved changes" : "Only in this window")
		: d.published ? (archived ? "Archived" : "Published") : "Saved draft";
	const confirm = mode === "archive" ? "Hide every published version from new choices? Saved work keeps its exact versions. Restore at any time from Archived."
		: mode === "deletePermanently" ? "Permanently delete all published versions? This cannot be undone. This ID can never be used again."
		: mode === "deleteDraft" ? "Delete this exact draft from the host? Published versions stay intact."
		: mode === "discard" ? "Discard the changes in this window? Any saved host copy will remain."
		: mode === "restore" ? "Show all versions in new choices again?" : "";
	function submit() {
		if (!mode || busy || conflict || (editing && staleDetails)) return;
		if (mode === "deletePermanently" && localBlocker(cache, hostId, projectId, cache.getQueryData<WorkflowDocument[]>(key) ?? [],
			d.ref, useWorkQueueDraftStore.getState().drafts[queueKey]?.settings.workflowRef)) {
			setMode(undefined);
			return;
		}
		write.mutate(mode, {
			onSuccess: () => close(name + ({
				details: " details saved.", archive: " archived.", restore: " restored.",
				deletePermanently: " deleted permanently.", deleteDraft: " draft deleted.", discard: " local changes discarded.",
			})[mode]),
			onError: () => { if (d.published) void assessment.refetch(); },
		});
	}
	return (
		<aside ref={pane} aria-label="Manage workflow" tabIndex={-1}
			className="flex w-full min-w-0 flex-col gap-3 rounded-xl border border-border bg-surface p-4 shadow-sm outline-none [overflow-wrap:anywhere] @3xl:sticky @3xl:top-3 @3xl:max-h-[calc(100dvh-6rem)] @3xl:overflow-auto @3xl:w-84 @3xl:shrink-0"
			onKeyDown={e => {
				if (e.key === "Escape" && !e.nativeEvent.isComposing) { e.stopPropagation(); back(); }
			}}>
			<div className="flex items-start justify-between gap-2">
				<div className="min-w-0">
					<p className="text-xs text-muted-foreground">{editing ? "Edit details" : mode ? labels[mode] : "Manage workflow"}</p>
					<h2 className="text-lg font-semibold">{name}</h2>
				</div>
				<Button variant="quiet" size="icon-sm" aria-label="Close details" disabled={busy} onClick={() => close()}><X /></Button>
			</div>
			{!editing && family?.description && <p className="whitespace-pre-wrap">{family.description}</p>}
			<div className="grid gap-1 rounded-lg bg-muted p-3 text-xs">
				<span className="text-muted-foreground">Workflow ID</span>
				<strong>{d.ref || "No revision yet"}</strong>
				<span>{projectId} · {supplied ? kind : status}{archived && !d.published && " · Family archived"}</span>
			</div>
			{saved && <p>{saved.ref} {hostCopy?.published ? "has been published." : !hostCopy ? "is no longer on the host." :
				hostCopy.revision !== saved.revision ? "has a newer host draft." : "has a saved host draft."} Your edits are local.</p>}
			{!editing && !supplied && d.published && <div className="grid gap-1 text-sm">
				{checking ? <p role="status">Checking saved uses…</p> : <>
					{facts && <p>{facts.versions} published {facts.versions === 1 ? "version" : "versions"} · {facts.uses.length} saved {facts.uses.length === 1 ? "use" : "uses"}</p>}
					{facts?.uses.slice(0, 4).map(use => <p className="text-xs text-muted-foreground" key={use}>{use}</p>)}
					{facts && facts.uses.length > 4 && <details>
						<summary className="cursor-pointer">Show {facts.uses.length - 4} more</summary>
						{facts.uses.slice(4).map(use => <p key={use} className="text-xs">{use}</p>)}
					</details>}
					{unknown && <p>{facts?.uncertain[0] ?? "The host could not verify all uses."}</p>}
					{assessment.isError && <Button variant="outline" onClick={() => assessment.refetch()}>Retry check</Button>}
					{blocker && <p>{blocker}</p>}
					{archived && blocked && <p>Permanent deletion is blocked until all uses are cleared and verified.</p>}
				</>}
			</div>}
			{conflict && <div role="alert" className="grid gap-2">
				<p>{current?.published && !d.published ? "This draft was published." : current ? "This workflow changed on the host." : "This version is no longer on the host."} Review the current card before trying again.</p>
				<Button variant="outline" onClick={() => close()}>Return to library</Button>
			</div>}
			{write.isError && <p role="alert" className="text-error">{write.error.message}</p>}
			{editing && staleDetails && !conflict && <div role="alert" className="grid gap-2">
				<p>The host updated <strong>{savedDetails.name}</strong>.</p>
				<p className="whitespace-pre-wrap">{savedDetails.description || "No description"}</p>
				<p>Reapply only the fields you changed, or cancel to discard your edits.</p>
				<Button variant="outline" onClick={reapply}>Reapply my edits</Button>
			</div>}
			{editing && <WorkflowDetails value={details} disabled={busy || staleDetails}
				change={value => remember({ ...pending, value })} />}
			{mode && !conflict ? <>
				{confirm && <p>{confirm}</p>}
				<div className="flex flex-wrap justify-end gap-2">
					<Button variant="outline" disabled={busy} onClick={() => {
						if (editing) {
							cache.removeQueries({ queryKey: editKey, exact: true });
							setPending({ generation: target.generation, original: savedDetails, value: savedDetails });
						}
						back();
					}}>Cancel</Button>
					<Button variant={editing || mode === "archive" || mode === "restore" ? "primary" : "destructive"}
						disabled={busy || (editing && (staleDetails || !details.name.trim())) || (mode === "deletePermanently" && blocked) ||
							(mode === "archive" && checking) || (mode === "deleteDraft" && hiddenDraft)}
						onClick={submit}>{busy ? "Saving…" : labels[mode]}</Button>
				</div>
			</> : !conflict && (supplied ? <p>AO supplies this {doc.example ? "template" : "workflow"}. Choose Duplicate as new in the editor to customise it.</p>
				: buffer ? <>
					<p>Open the draft to keep editing. Discarding only removes this local copy.</p>
					<Button variant="destructive-ghost" onClick={() => setMode("discard")}><Trash2 />Discard local changes</Button>
				</> : <>
					<Button variant="outline" onClick={() => setMode("details")}><Pencil />Edit details</Button>
					{d.published && <Button variant="outline" onClick={() => setMode(archived ? "restore" : "archive")}>
						{archived ? <RotateCcw /> : <Archive />}{archived ? labels.restore : labels.archive}
					</Button>}
					{hiddenDraft && <p>Resolve your local changes before deleting the host draft.</p>}
					{(!d.published || archived) && <Button variant="destructive-ghost" disabled={hiddenDraft || (d.published && blocked)}
						onClick={() => setMode(d.published ? "deletePermanently" : "deleteDraft")}>
						<Trash2 />{d.published ? labels.deletePermanently : labels.deleteDraft}
					</Button>}
				</>)}
		</aside>
	);
}
