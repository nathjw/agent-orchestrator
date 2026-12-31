import { ActionRow, FileIcon } from "./ActionRow";
import { CircleCheck } from "lucide-react";
import { workflowLabel } from "../../packages/product-ui/src/workflow-default";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { AttachmentList, AttachmentRows, digest, dispose } from "./Attachments";
import { BriefEditor } from "./BriefEditor";
import { HostError, StaleWrite, type WriteGuard } from "./client";
import { useLive } from "./discovery";
import { sizeLabel, useEvidence } from "./Evidence";
import { local, validateSelection, type Address, type FileEntry } from "./files";
import { useQueueEdits } from "./FileScreens";
import type { Host } from "./hosts";
import { eligibility, readItem, type Item, type Queue } from "./queue";
import { itemContent, withQueueGuard } from "./queueActions";
import { approvalIssue, consequence, formFor, queueFieldIssue, queueProblem, reviewDifference, reviewedBody, reviewerSources, reviewQueue, updateFields, workFields,
	writeQueueItem, type QueueForm, type QueueReview } from "./queueItemForm";
import { queueSections, useReviewerModels } from "./QueueFields";
import { Confirmation, Sheet } from "./Surface";
import { QueryState } from "./TaskList";
import { useQueue } from "./useQueue";
import { useReviewOpening, WorkSummary } from "./WorkReview";
import { WorkTitle, WorkReadiness } from "./WorkFields";
import { draftGuidance, workIssue, workOptions, type FieldIssue, type WorkSettings } from "./workSettings";
import { DraftField, useCommitView, useDraft, useSaveDrafts, useView, type Scope } from "./Workspace";
import "./queue-editor.css";

interface Props {
	host: Host;
	address: Address;
	latest?: Item | null;
	reviewOnOpen?: boolean;
	stale?: boolean;
	itemFailed?: boolean;
	lane?: string;
	close: () => void;
	saved: (item: Item) => void;
	reload?: () => void;
}

interface Attempt { id: string; hash: string; pending?: boolean; retired?: boolean }

export function QueueEditor(props: Props) {
	const { address, latest, lane, close } = props;
	const { project, instance, owner: agent, version, draft } = address.scope;
	const scope = { project, instance, agent, version, form: "queue/" + draft };
	const { view, query, refresh } = useQueue(true)!;
	const [stored, store] = useView<QueueForm | undefined>(scope, "form", undefined);
	const initial = stored ?? (view && latest !== null && formFor(view, lane ?? "", latest));
	if (!initial && (view || latest === null)) return <PhoneCopy address={address} scope={scope} close={close} lane={lane} deleted={latest === null} />;
	if (!view || !initial) return <Sheet title="Work item" close={close}>
		<QueryState query={query} name="queue settings" />
		{query.error && <button className="secondary" onClick={refresh}>Retry</button>}
	</Sheet>;
	return <Editor {...props} scope={scope} form={initial} store={store} view={view} />;
}

// Keep the recovery link tied to the original scope even when an edit is
// being prepared as a separate draft.
function usePhoneIndex(address: Address, lane?: string) {
	const { project, owner, instance, version, draft } = address.scope;
	const [edits, index, readEdits] = useQueueEdits(project);
	const [creations, list, readCreations] = useCreations(project);
	const matches = (e: typeof edits[number]) => e.item === owner && e.instance === instance && e.revision === version;
	const listed = lane === undefined ? edits.some(matches) : creations.some(c => c.draft === draft);
	function register() {
		if (listed) return;
		if (lane === undefined) index([...edits, { item: owner, instance, revision: version }]);
		else list([...creations, { draft, lane }]);
	}
	function unlist() {
		if (lane === undefined) {
			const remaining = readEdits().filter(e => !matches(e));
			index(remaining.length ? remaining : undefined);
		} else {
			const remaining = readCreations().filter(c => c.draft !== draft);
			list(remaining.length ? remaining : undefined);
		}
	}
	return { listed, register, unlist };
}

// FileComposer edits and Chat captures can have content without a settings
// snapshot. Never infer a writable form from an incompatible or deleted item.
function PhoneCopy({ address, scope, close, lane, deleted }: Pick<Props, "address" | "close" | "lane"> & {
	scope: Scope; deleted: boolean;
}) {
	const { project, owner, version } = address.scope;
	const { client, refresh } = useQueue()!;
	const { listed, unlist } = usePhoneIndex(address, lane);
	const [draft, setDraft] = useDraft(scope);
	const [title, rename] = useView(scope, "title", "");
	const [files, select] = useView<FileEntry[]>(scope, "files", []);
	const [, remember] = useView<Attempt | undefined>(scope, "intentId", undefined);
	const { open, viewer } = useEvidence(scope, client);
	const [confirm, ask] = useState(false);
	function discard() {
		dispose(address, files);
		select(undefined);
		rename(undefined);
		setDraft(undefined);
		remember(undefined);
		unlist();
		close();
	}
	if (!listed && !title && !draft.text && !files.length) return <Sheet title="Work item" close={close}>
		<p role="alert">Can’t safely edit these settings on this phone. Check the task type, Chat lead and queue defaults on Desktop.</p>
		<button className="secondary" onClick={refresh}>Retry</button>
	</Sheet>;
	return <Sheet title="Phone copy" close={close} actions={
		<button className="secondary" onClick={() => ask(true)}>Discard</button>}>
		<section className="work-fields">
			<small>{project} · {lane === undefined ? owner + " · Revision " + version : "Phone only"}</small>
			<p>{deleted ? "The host item was deleted. This older phone copy has no saved settings." :
				"This phone can’t edit the host’s work settings. Check them on Desktop."} Select the text to copy it.</p>
			{title && <label>Title<input readOnly value={title} /></label>}
			<DraftField label="Brief" scope={scope} readOnly />
			{files.map(file => local(file) ?
				<ActionRow key={file.id} icon={<FileIcon path={file.name} />} onClick={() => open({ ...address, file: file.id, name: file.name, bytes: file.bytes, mimeType: file.mimeType })}>
					Preview {file.name} · {sizeLabel(file.bytes)}</ActionRow> :
				<small key={file.path}>{file.name} · {sizeLabel(file.bytes)} · {deleted ? "Original host file unavailable" : "Host file · Check on Desktop"}</small>)}
		</section>
		{!deleted && <button className="secondary" onClick={refresh}>Retry settings</button>}
		{viewer}
		{confirm && <Confirmation title="Discard phone copy?" cancel={() => ask(false)} confirmLabel="Discard" confirm={discard}>
			Unsaved text and file selections will be lost.
		</Confirmation>}
	</Sheet>;
}

function Editor({ host, address, latest, lane, stale, itemFailed, reviewOnOpen, close, saved, reload, scope, form, store, view }: Props & {
	scope: Scope; form: QueueForm; store: (form?: QueueForm) => void; view: Queue;
}) {
	const { project, version, instance } = address.scope;
	const { client, ready, refresh, afterWrite, query, epoch, mutation } = useQueue()!;
	const { register, unlist } = usePhoneIndex(address, lane);
	const [draft, setDraft] = useDraft(scope, latest?.prompt);
	const [title, rename] = useView(scope, "title", latest?.title ?? "");
	const [files, select] = useView<FileEntry[]>(scope, "files", latest?.attachments ?? []);
	const [taskType, switchTask] = useState<WorkSettings["taskType"]>();
	const [attempt, remember] = useView<Attempt | undefined>(scope, "intentId", undefined);
	const durable = useSaveDrafts();
	const checkpoint = useCommitView<Attempt>(scope, "intentId");
	const [, anchor] = useView(scope, "anchor", undefined);
	const [dirty, mark] = useView(scope, "changed", false);
	const [confirm, ask] = useState<"discard" | "reload" | "copy" | "recorded">();
	const [review, show] = useState<QueueReview>();
	const [protecting, protect] = useReviewOpening();
	// A host check can reject promotion while the same settings are valid for a draft.
	const [reviewIssue, setReviewIssue] = useState<FieldIssue>();
	const [consent, approve] = useState("");
	const [busy, lock] = useState(false);
	const [picking, pick] = useState(false);
	const [access, check] = useState<"checking" | "expired" | "ready">("checking");
	const expired = access === "expired";
	const [error, report] = useState("");
	const [missing, disable] = useState("");
	useEffect(() => disable(""), [client]);
	const active = useRef<AbortController | null>(null);
	const warning = useRef<HTMLParagraphElement>(null);
	useLayoutEffect(() => { warning.current?.scrollIntoView?.({ block: "nearest" }); }, [error, review]);
	const creating = lane !== undefined || !!form.copy;
	const original = useRef(latest);
	const conflict = !creating && (!latest || !eligibility(latest).editable || !!latest.draft !== form.draft ||
		original.current && itemContent(original.current) !== itemContent(latest) ||
		String(latest.revision) !== version || JSON.stringify([latest.id, latest.createdAt]) !== instance);
	const item = !creating && !conflict ? latest ?? undefined : undefined;
	const { open, openSaved, downloadSaved, viewer } = useEvidence(scope, client, false,
		{ handle: address.handle, item, revision: Number(version), files, refresh });
	const settings = workFields(form);
	const brief = { title, prompt: draft.text, files, settings };
	const config = useLive(client, project, "queue-options/" + settings.worker,
		async (api, signal) => ({ options: await workOptions(api, project, settings.worker, signal), mutation }), { epoch });
	const options = config.value?.options;
	const reviewerModels = useReviewerModels(options);
	const retired = creating && attempt?.retired;
	const receipt = useLive(creating && attempt && !retired && !busy ? client : undefined, project, attempt?.id ?? "",
		(api, signal) => readItem(api, project, "wq-" + attempt!.id, signal), { epoch });
	const found = creating && attempt && !retired ? receipt.value : undefined;
	const remote = creating && files.some(f => !local(f));
	const reason = queueFieldIssue(form, view, item) ?? (remote ? { message: "Reattach or remove files owned by the original item." } :
		options && (approvalIssue(form, options) ?? workIssue(brief, options, form.draft ? "draft" : "queue")));
	const unavailable = !!missing || !ready || stale || !config.verified || config.value?.mutation !== mutation || !options || !!reason ||
		picking || access !== "ready" || conflict || !!retired;
	const blocked = unavailable || busy || !!(creating && attempt && (!receipt.verified || receipt.loading || receipt.value !== null));
	// A live read can show our own new revision before the write reply.
	// Availability gates dispatch. The receipt belongs to the submitted copy.
	const key = JSON.stringify([address, form, brief]);
	const current = useRef({ key, client, unavailable });
	current.current = { key, client, unavailable };
	const showConflict = conflict && !busy;
	const isEdit = lane === undefined;
	// Pin the complete phone copy once, before background reads can advance
	// its source. The host sees only read operations until an explicit save.
	useLayoutEffect(() => {
		store(form);
		rename(title);
		setDraft(draft);
		select(files);
		register();
	}, []);
	useEffect(() => () => active.current?.abort(), []);
	useEffect(() => {
		let live = true;
		check("checking");
		void validateSelection(address, files).then(() => { if (live) check("ready"); }, () => { if (live) check("expired"); });
		return () => { live = false; };
	}, [files, client]);
	function dismiss() { show(undefined); approve(""); }
	// Reconciliation gates Save. Submission checks the complete review identity
	// again, so unrelated activity need not interrupt reading or clear consent.
	useEffect(() => { dismiss(); setReviewIssue(undefined); }, [showConflict, client, client?.continuity]);
	function change(patch: Partial<QueueForm>) {
		const next = { ...form, ...patch };
		const { autoReview, additionalReviewers } = next.settings;
		// Keep configured slots when the reviewer section collapses.
		if (!autoReview && additionalReviewers?.some(row => !row.harness)) {
			next.reviewerSources = reviewerSources(next).filter((_, i) => !i || additionalReviewers[i - 1]?.harness);
			next.settings = { ...next.settings, additionalReviewers: additionalReviewers.filter(row => row.harness) };
		}
		store(next);
		setReviewIssue(undefined);
		mark(true);
		report("");
	}
	function clear() {
		dispose(address, files);
		unlist();
		store();
		rename(undefined);
		select(undefined);
		setDraft(undefined);
		remember(undefined);
		anchor(undefined);
		mark(undefined);
	}
	function leave() {
		if (busy || picking) return;
		// Older FileComposer workspaces saved changed content without a dirty bit.
		const unchanged = isEdit ? item && title === (item.title ?? "") && draft.text === item.prompt &&
			JSON.stringify(files) === JSON.stringify(item.attachments ?? []) : !title && !draft.text;
		if (!dirty && !attempt && !conflict && !files.some(local) && unchanged) clear();
		close();
	}
	// Review is transient. Opening a proposal, restoring a draft or resuming
	// after a disconnect can never supply the second, confirming tap.
	const opening = useRef(reviewOnOpen);
	useEffect(() => {
		if (!opening.current || blocked || !item?.draft || !form.draft) return;
		opening.current = false;
		void submit(false);
	}, [blocked, item, form]);
	async function submit(asDraft: boolean, confirmed?: QueueReview) {
		opening.current = false;
		if (!client || blocked || active.current || !options || !asDraft && form.copy || asDraft && !form.draft) return;
		const controller = new AbortController();
		const signal = controller.signal;
		active.current = controller;
		lock(true);
		setReviewIssue(undefined);
		report("");
		let sent = false;
		let intent: Attempt | undefined;
		let first: QueueReview | undefined;
		const sameCopy = () => !signal.aborted && current.current.key === key && current.current.client === client;
		const canSubmit = () => sameCopy() && !current.current.unavailable;
		const checked = async (guard: WriteGuard) => {
			if (!canSubmit()) return;
			const result = await reviewQueue(client, address, { ...form, draft: asDraft }, brief, options, signal, item, view);
			if (!canSubmit()) return;
			if (!guard.current()) throw new StaleWrite("queue");
			if (result.issues.length) {
				// The review may have discovered a newer catalogue than the open editor.
				if (result.fieldIssue?.section === "Agent" && !workIssue(brief, options, "queue")) config.refresh();
				if (asDraft) {
					if (result.fieldIssue?.section && result.issues.length === 1) setReviewIssue(result.fieldIssue);
					else report(result.issues.join(" "));
				} else { approve(""); show(result); }
				return;
			}
			if (!asDraft && confirmed?.identity !== result.identity) {
				approve("");
				show(result);
				if (confirmed) report(reviewDifference(confirmed, result) + " Review and confirm again.");
				return;
			}
			if (first && first.identity !== result.identity) {
				report(reviewDifference(first, result) + " Check the draft before saving.");
				refresh();
				return;
			}
			first = result;
			if (!creating) await durable();
			if (creating && !intent) {
				const body = reviewedBody(result, consent);
				const hash = await digest(JSON.stringify([address.scope, body, files]));
				if (signal.aborted) return;
				if (attempt) {
					const recorded = await readItem(client, project, "wq-" + attempt.id, signal);
					if (recorded) { dismiss(); receipt.refresh(); return; }
				}
				if (attempt?.pending && attempt.hash !== hash) {
					dismiss();
					report("An earlier approval is unconfirmed. Check the host before preparing a separate draft.");
					return;
				}
				intent = { hash, pending: !asDraft, id: attempt?.hash === hash ? attempt.id : crypto.randomUUID() };
				try { await checkpoint(intent, signal); }
				catch { report("Couldn’t save recovery details on this phone. Nothing sent."); return; }
			}
			if (!canSubmit()) return;
			return writeQueueItem(client, address, {
				review: result, confirmedIdentity: confirmed?.identity, consent, item, requestId: intent?.id,
				dispatched: () => { sent = true; },
			}, { ...guard, current: () => canSubmit() && guard.current() }, signal);
		};
		try {
			const row = await withQueueGuard(client, project, signal, checked);
			if (!row || !sameCopy()) return;
			clear();
			saved(row);
		} catch (cause) {
			if (signal.aborted) return;
			if (sent && intent && cause instanceof HostError && cause.status === 409 && cause.body?.code === "WORK_QUEUE_ITEM_RETIRED") {
				dismiss();
				remember({ ...intent, retired: true });
				return;
			}
			// An older strict decoder rejects the reader key. Never retry without it.
			const incompatible = sent && confirmed?.body.settings.workflowRef && cause instanceof HostError &&
				cause.status === 400 && cause.body?.code === "INVALID_JSON";
			const rejected = cause instanceof HostError && cause.status === 409 && cause.body?.code === "WORKFLOW_READERS_CHANGED";
			// A rejection only settles this write, not an earlier attempt with a lost reply.
			if (sent && intent && intent.id !== attempt?.id && (rejected || incompatible)) remember(undefined);
			if (cause instanceof HostError && cause.unsupported) disable(queueProblem(cause));
			if (!sent && cause instanceof HostError && (cause.status === 409 || cause.status === 404)) refresh();
			report(incompatible ? "Update AO on the host to verify workflow readers before approval." : queueProblem(cause, sent));
			dismiss();
		} finally {
			active.current = null;
			if (!signal.aborted) {
				lock(false);
				if (sent) { client.invalidate(); afterWrite(); }
				else if (intent) remember(attempt);
			}
		}
	}
	function cancelReview() {
		if (busy) return;
		if (review?.fieldIssue?.section) setReviewIssue(review.fieldIssue);
		dismiss();
	}
	const pending = !form.draft;
	const guidance = !pending && options && !reason && !config.error && access === "ready" && draftGuidance(brief, options);
	const comparison = found ?? (conflict ? latest : undefined);
	const laneName = view.lanes.find(l => l.id === form.laneId)?.name || form.laneId || "Choose lane";
	const state = creating ? "Phone only" : (pending ? "Pending" : "Draft") + " · r" + version;
	const status = found ? "Create recorded on host" : !latest ? "Item deleted on the host" :
		latest.state === "in_progress" ? "This work has already started." :
		latest.state === "pending" && !latest.draft && form.draft ? "This item is already pending." : "This item changed";
	const notice = conflict && error === status ? "" : error;
	const checkingReceipt = attempt && creating && !retired && !found && !receipt.error && !receipt.verified;
	const progress = busy ? "Checking item…" :
		!client ? undefined : checkingReceipt ? "Checking previous save…" :
		!config.verified && !config.error ? "Loading settings…" : undefined;
	const actions = <>
		<button className={pending || form.copy ? undefined : "secondary"} disabled={blocked || !!attempt?.pending}
			aria-busy={busy} onClick={e => { protect(pending && e.detail > 0); void submit(!pending); }}>{pending ? "Review pending" : "Save draft"}</button>
		{!pending && !form.copy && <button disabled={blocked} aria-busy={busy} onClick={e => { protect(e.detail > 0); void submit(false); }}>Review</button>}
	</>;
	const notices = <>
		{(showConflict || found) && <section className="queue-conflict" tabIndex={-1}>
			<strong className="queue-alert">{status}</strong>
			<div className="work-grid">
				{comparison && <HostCopy item={comparison} view={view} />}
				<section>
					<small>Phone copy{!found && " · Based on revision " + version}</small>
					<strong>{title}</strong><p className="queue-brief" tabIndex={0}>{draft.text}</p>
					<small>{view.lanes.find(l => l.id === form.laneId)?.name || form.laneId} · {workflowLabel(settings)}
						{" · "}{settings.worker} · {form.category}</small>
				</section>
			</div>
			<div className="work-grid">
				{found ? <button className="secondary" onClick={() => ask("recorded")}>Use recorded item</button> :
					latest && <button className="secondary" onClick={() => ask("reload")}>Use latest</button>}
				<button onClick={() => ask("copy")}>Copy my edits</button>
			</div>
		</section>}
		{item?.settings?.workflowPublisher && <p>Publisher · @{item.settings.workflowPublisher.login}. Confirm the current publisher again at Review.</p>}
		{form.copy && <p>Separate unapproved draft. Files saved on the original stay there.</p>}
		<QueryState query={query} name="the queue" />
		{guidance && <p role="status">{guidance}</p>}
		{config.error?.operation === "getWorkflowCatalogue" && config.error.unsupported ?
			<p role="alert">Update AO on the host and reconnect to check workflows.</p> :
			config.error && <QueryState query={config} name="agent and workflow choices" />}
		{(config.error || query.error || receipt.error || itemFailed || error) && <button className="secondary" onClick={refresh}>Retry</button>}
		{retired && <>
			<p role="alert">The previous draft was deleted on the host. Your phone copy is still here.</p>
			<button className="secondary" onClick={() => ask("copy")}>Prepare separate draft</button>
		</>}
		{attempt && creating && !retired && !busy && !found && !checkingReceipt && <p role="status">{receipt.value === null && !receipt.error ?
			attempt.pending ? "No receipt found. Review the unchanged item to retry the same approval." :
			"No receipt found. Retry unchanged to reuse the request ID. Changes create a separate draft." :
			"Can’t check the previous save. Reconnect or retry."}</p>}
		{attempt?.pending && !found && !retired && !busy && receipt.value === null &&
			<button className="secondary" onClick={() => ask("copy")}>Prepare separate draft</button>}
		{!review && (missing || notice || expired) && <p role="alert">{missing || notice || "Remove unavailable files and select them again."}</p>}
	</>;
	return <BriefEditor refresh={() => Promise.all([query.refreshIfIdle(), config.refreshIfIdle(), receipt.refreshIfIdle()])} title={creating ? "New work item" : "Edit work item"} subtitle={laneName + " · " + state}
		label="Work item editor" close={leave} actions={actions} notices={notices} disabled={busy} progress={review ? undefined : progress}
		edited={() => { mark(true); report(""); }}
		issue={!missing && !error && !expired && (dirty || pending || item) ? reason ?? reviewIssue : undefined}
		heading={<WorkTitle scope={scope} mode="queue" title={title} rename={rename} />}
		brief={<DraftField scope={scope} original={latest?.prompt} label="Brief" />}
		attachments={<AttachmentList stack files={files} address={address} preview={open} saved={openSaved} download={downloadSaved}
			change={next => { select(next); mark(true); report(""); }} disabled={busy}
			checking={access === "checking"} expired={expired} pending={picking} status={pick} />}
		sections={queueSections({ form, view, scope, item, change, options, client, switchTask, reviewerModels })}
		more={hide => <>
			<button className="ghost danger" disabled={busy || picking} onClick={() => { hide(); ask("discard"); }}>Discard</button>
			<strong>{host.label} · {project}</strong>
			<small>{host.address}</small>
			{title && <small>{title}</small>}
			<small>{laneName} · {state}</small>
			{item?.raisedByAgent && <small>Proposed by {item.raisedByAgent.name} · {item.raisedByAgent.sessionId}</small>}
			<small>{pending ? "Saving keeps this work eligible. " + consequence(view, form, item) :
				"Drafts can’t start until a person approves them."}</small>
			<small>Back keeps unsaved edits on this phone.</small>
		</>}>
		{!review && viewer}
		{taskType && <Confirmation title="Change task type?" confirmLabel="Change type" cancel={() => switchTask(undefined)}
			confirm={() => {
				change(updateFields(form, { ...settings, taskType, workflowRef: "", output: "" }));
				switchTask(undefined);
			}}>This replaces {settings.workflowRef} with the default workflow and clears the expected output.
			{taskType === "planning" && " Planning also turns off Auto Review and Auto Merge."}</Confirmation>}
		{confirm && <Confirmation title={confirm === "copy" ? "Prepare a separate draft?" : "Discard phone copy?"}
			confirmLabel={confirm === "copy" ? "Prepare draft" : "Discard"} cancel={() => ask(undefined)} confirm={() => {
				ask(undefined);
				if (confirm === "copy") {
					if (!retired || attempt?.pending) change({ draft: true, copy: true });
					remember(undefined);
					dismiss();
					return;
				}
				if (confirm === "recorded" && found) { clear(); saved(found); return; }
				clear();
				if (confirm === "reload") reload?.();
				else close();
			}}>{confirm === "copy" ? retired ? "Keep your edits and files. Save draft will create a new item with a fresh ID." :
				"Keep your edits and clear approval. Reattach host files before saving." :
				"Unsaved text, settings and file selections will be lost. Saved work stays on the host."}</Confirmation>}
		{review && <Sheet panel="work-review" title={pending ? "Keep work pending?" : "Approve this work?"} close={cancelReview}
			dismissDisabled={busy} progress={busy ? "Saving item…" : undefined} actions={<>
				<button className="secondary" disabled={busy} onClick={cancelReview}>Cancel</button>
				<button aria-busy={busy} disabled={blocked || !!review.issues.length ||
					(review.preview?.panel?.active ? consent !== review.identity : protecting)}
					onClick={() => void submit(false, review)}><CircleCheck aria-hidden />{pending ? "Save pending" : "Mark pending"}</button>
			</>}>
			<WorkSummary review={review} host={host} attachments={
				<AttachmentRows files={review.brief.files} download={downloadSaved} disabled={busy} preview={file =>
					local(file) ? open({ ...address, file: file.id, name: file.name, bytes: file.bytes, mimeType: file.mimeType }) : openSaved(file)} />
			}>
				{!busy && (error || unavailable) && <p role="alert" ref={warning}>
					{error || reason?.message || missing || "Close the review and refresh the work item."}</p>}
				<WorkReadiness issues={review.issues} preview={review.preview} checked={consent === review.identity}
					disabled={blocked} consent={value => approve(value ? review.identity : "")} />
			</WorkSummary>
			{viewer}
		</Sheet>}
	</BriefEditor>;
}

function HostCopy({ item, view }: { item: Item; view: Queue }) {
	return <section>
		<small>Host · {item.draft ? "Draft" : item.outcome || item.phase} · Revision {item.revision}</small>
		<strong>{item.title}</strong><p className="queue-brief" tabIndex={0}>{item.prompt}</p>
		<small>{view.lanes.find(l => l.id === item.laneId)?.name || item.laneId} · {workflowLabel(item.settings ?? {})}
			{" · "}{item.settings?.lead.agent} · {item.category}</small>
	</section>;
}

export function queueScope(project: string, draft: string) {
	return { project, instance: project, agent: project, form: "queue/" + draft, version: "1" };
}


export function useCreations(project: string) {
	return useView<{ draft: string; lane: string }[]>({ project, form: "queue-edit" }, "new", []);
}
