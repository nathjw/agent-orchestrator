import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { AttachmentList, AttachmentRows, digest, dispose } from "./Attachments";
import { HostError } from "./client";
import { useLive } from "./discovery";
import { sizeLabel, useEvidence } from "./Evidence";
import { local, validateSelection, type Address, type FileEntry } from "./files";
import { useQueueEdits } from "./FileScreens";
import type { Host } from "./hosts";
import { eligibility, readItem, type Item, type Queue } from "./queue";
import { consequence, formFor, queueIssue, queueProblem, reviewedBody, reviewQueue, updateFields, workFields,
	writeQueueItem, type QueueForm, type QueueReview } from "./queueItemForm";
import { Prerequisites, QueueReviewSummary, ReviewFields } from "./QueueFields";
import { Confirmation, Sheet } from "./Surface";
import { QueryState } from "./TaskList";
import { useQueue } from "./useQueue";
import { Choice, WorkFields, WorkReadiness } from "./WorkFields";
import { validateWork, workOptions } from "./workSettings";
import { DraftField, ReadingPane, useCommitView, useDraft, useSaveDrafts, useView, type Scope } from "./Workspace";
import "./queue-editor.css";

interface Props {
	host: Host;
	address: Address;
	latest?: Item | null;
	reviewOnOpen?: boolean;
	stale?: boolean;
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
		<button className="secondary" onClick={refresh}>Refresh</button>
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
		<button className="secondary" onClick={refresh}>Refresh</button>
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
				<button key={file.id} className="secondary" onClick={() => open({ ...address, file: file.id, name: file.name })}>
					Preview {file.name} · {sizeLabel(file.bytes)}</button> :
				<small key={file.path}>{file.name} · {sizeLabel(file.bytes)} · {deleted ? "Original host file unavailable" : "Host file · Check on Desktop"}</small>)}
		</section>
		{!deleted && <button className="secondary" onClick={refresh}>Refresh settings</button>}
		{viewer}
		{confirm && <Confirmation title="Discard phone copy?" cancel={() => ask(false)} confirmLabel="Discard" confirm={discard}>
			Unsaved text and file selections will be lost.
		</Confirmation>}
	</Sheet>;
}

function Editor({ host, address, latest, lane, stale, reviewOnOpen, close, saved, reload, scope, form, store, view }: Props & {
	scope: Scope; form: QueueForm; store: (form?: QueueForm) => void; view: Queue;
}) {
	const { project, version, instance } = address.scope;
	const { client, ready, refresh, query, epoch } = useQueue()!;
	const { register, unlist } = usePhoneIndex(address, lane);
	const [draft, setDraft] = useDraft(scope, latest?.prompt);
	const [title, rename] = useView(scope, "title", latest?.title ?? "");
	const [files, select] = useView<FileEntry[]>(scope, "files", latest?.attachments ?? []);
	const [expanded, expand] = useView(scope, "options", false);
	const [attempt, remember] = useView<Attempt | undefined>(scope, "intentId", undefined);
	const durable = useSaveDrafts();
	const checkpoint = useCommitView<Attempt>(scope, "intentId");
	const [, anchor] = useView(scope, "anchor", undefined);
	const [dirty, mark] = useView(scope, "changed", false);
	const [confirm, ask] = useState<"discard" | "reload" | "copy" | "recorded">();
	const [review, show] = useState<QueueReview>();
	const [consent, approve] = useState("");
	const [busy, lock] = useState(false);
	const [picking, pick] = useState(false);
	const [access, check] = useState<"checking" | "expired" | "ready">("checking");
	const expired = access === "expired";
	const [error, report] = useState("");
	const [missing, disable] = useState("");
	useEffect(() => disable(""), [client]);
	const active = useRef<AbortController | null>(null);
	const creating = lane !== undefined || !!form.copy;
	const conflict = !creating && (!latest || !eligibility(latest).editable || !!latest.draft !== form.draft ||
		String(latest.revision) !== version || JSON.stringify([latest.id, latest.createdAt]) !== instance);
	const item = !creating && !conflict ? latest ?? undefined : undefined;
	const { open, openSaved, viewer } = useEvidence(scope, client, false,
		{ handle: address.handle, item, revision: Number(version), files, refresh });
	const settings = workFields(form);
	const brief = { title, prompt: draft.text, files, settings };
	const config = useLive(client, project, "queue-options/" + settings.worker,
		(api, signal) => workOptions(api, project, settings.worker, signal), { epoch });
	const options = config.value;
	const retired = creating && attempt?.retired;
	const receipt = useLive(creating && attempt && !retired && !busy ? client : undefined, project, attempt?.id ?? "",
		(api, signal) => readItem(api, project, "wq-" + attempt!.id, signal), { epoch });
	const found = creating && attempt && !retired ? receipt.value : undefined;
	const remote = creating && files.some(f => !local(f));
	const reason = queueIssue(form, view, item) || (remote ? "Reattach or remove files owned by the original item." :
		options && validateWork(brief, options, form.draft ? "draft" : "queue"));
	const blocked = !!missing || !ready || stale || !options || !!reason || config.loading || !!config.error ||
		picking || access !== "ready" || conflict || busy || !!retired || !!(creating && attempt && (receipt.loading || receipt.value !== null || receipt.error));
	const key = JSON.stringify([form, brief, client?.scope]);
	const current = useRef(key);
	current.current = key;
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
	useEffect(() => { dismiss(); }, [conflict, client]);
	function change(patch: Partial<QueueForm>) {
		const next = { ...form, ...patch };
		const { autoReview, additionalReviewers } = next.settings;
		// Planning and disabling Auto Review both hide the reviewer controls.
		if (!autoReview && additionalReviewers?.some(row => !row.harness))
			next.settings = { ...next.settings, additionalReviewers: additionalReviewers.filter(row => row.harness) };
		store(next);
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
		expand(undefined);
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
		report("");
		const checked = client.version;
		let sent = false;
		let intent: Attempt | undefined;
		try {
			const result = await reviewQueue(client, address, { ...form, draft: asDraft }, brief, options, signal, item);
			if (signal.aborted || key !== current.current) return;
			if (client.version !== checked || !client.writable) {
				report("The host refreshed during the check. Review and try again.");
				return;
			}
			if (result.issues.length) {
				if (asDraft) report(result.issues.join(" "));
				else { approve(""); show(result); }
				return;
			}
			if (!asDraft && confirmed?.identity !== result.identity) {
				approve("");
				show(result);
				if (confirmed) report("Settings changed. Review the updated values and confirm again.");
				return;
			}
			if (!creating) await durable();
			if (creating) {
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
			if (signal.aborted || key !== current.current) return;
			sent = true;
			const row = await writeQueueItem(client, address, {
				review: result, confirmedIdentity: confirmed?.identity, consent, item, requestId: intent?.id,
			}, checked, signal);
			if (signal.aborted || key !== current.current) return;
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
			report(incompatible ? "Update AO on the host to verify workflow readers before approval." : queueProblem(cause));
			dismiss();
		} finally {
			active.current = null;
			if (!signal.aborted) {
				lock(false);
				if (sent) { client.invalidate(); refresh(); }
			}
		}
	}
	const pending = !form.draft;
	const comparison = found ?? (conflict ? latest : undefined);
	const actions = <>
		<button className="ghost" disabled={busy || picking} onClick={() => ask("discard")}>Discard</button>
		<button className={pending || form.copy ? undefined : "secondary"} disabled={blocked || !!attempt?.pending}
			onClick={() => void submit(!pending)}>{busy ? "Checking…" : pending ? "Review pending" : "Save draft"}</button>
		{!pending && !form.copy && <button disabled={blocked} onClick={() => void submit(false)}>Review &amp; approve</button>}
	</>;
	return <Sheet guardEdits title={creating ? "New work item" : "Edit work item"} close={leave} actions={actions}>
		<ReadingPane scope={scope} label="Work item editor">
			<section className="queue-editor">
				<div className="queue-bar"><small>{host.label} · {project}{item && " · Revision " + version}</small>
					<strong>{creating ? "Phone only" : pending ? "Pending" : "Draft"}</strong></div>
				{item?.raisedByAgent && <small>Proposed by {item.raisedByAgent.name} · {item.raisedByAgent.sessionId}</small>}
				{(conflict || found) && <section className="queue-conflict" tabIndex={-1}>
					<strong className="queue-alert">{found ? "Create recorded on host" : latest ? "This item changed" : "Item deleted on the host"}</strong>
					<div className="work-grid">
						{comparison && <HostCopy item={comparison} view={view} />}
						<section>
							<small>Phone copy{!found && " · Based on revision " + version}</small>
							<strong>{title}</strong><p className="queue-brief" tabIndex={0}>{draft.text}</p>
							<small>{view.lanes.find(l => l.id === form.laneId)?.name || form.laneId} · {settings.workflowRef || "Default"}
								{" · "}{settings.worker} · {form.category}</small>
						</section>
					</div>
					<div className="work-grid">
						{found ? <button className="secondary" onClick={() => ask("recorded")}>Use recorded item</button> :
							latest && <button className="secondary" onClick={() => ask("reload")}>Use latest</button>}
						<button onClick={() => ask("copy")}>Copy my edits</button>
					</div>
				</section>}
				{form.copy && <p>Separate unapproved draft. Files saved on the original stay there.</p>}
				{!client && <p role="status">Offline. Edits stay on this phone. Reconnect to save.</p>}
				<QueryState query={query} name="the queue" />
				<QueryState query={config} name="agent and workflow choices" />
				{(config.error || query.error || stale || error) && <button className="secondary" onClick={refresh}>Refresh</button>}
				<fieldset disabled={busy} onChangeCapture={() => { mark(true); report(""); }}>
					<div className="work-grid">
						<Choice label="Lane" value={form.laneId} rows={view.lanes.map(l => [l.id, l.name + (l.paused ? " · Paused" : "")])}
							change={laneId => change({ laneId })} />
						<Choice label="Category" value={form.category} rows={[["feature", "Feature"], ["bug", "Bug"], ["chore", "Chore"], ["other", "Other"]]}
							change={category => change({ category: category as QueueForm["category"] })} />
					</div>
					<WorkFields scope={scope} mode="queue" settings={settings} options={options} title={title} rename={rename}
						change={next => change(updateFields(form, next))} expanded={expanded} toggle={() => expand(!expanded)}
						extra={<>
							<label className="choice"><input type="checkbox" checked={form.parallelisable}
								onChange={e => change({ parallelisable: e.target.checked })} />Parallelisable · Allow overlap within lane limits</label>
							<Prerequisites scope={scope} form={form} view={view} item={item} change={change} />
						</>} review={<ReviewFields form={form} change={change} options={options} client={client} />}>
						<AttachmentList files={files} address={address} preview={open} saved={openSaved} change={next => { select(next); mark(true); }}
							disabled={busy} checking={access === "checking"} expired={expired} pending={picking} status={pick} />
					</WorkFields>
				</fieldset>
				<small>{settings.worker} · {settings.model || "Default model"} · {settings.budget ? "$" + settings.budget + " USD" : "Unlimited"}
					{form.settings.autoReview && " · Auto Review"}{form.settings.autoMerge && " · Auto Merge"}</small>
				<p>{pending ? "Saving keeps this work eligible. " + consequence(view, form, item) :
					"Drafts can’t start until a person approves them."}</p>
				<small>Back keeps unsaved edits on this phone.</small>
			</section>
		</ReadingPane>
		{!review && viewer}
		{(conflict || found) && <button className="secondary compare-edits" onClick={event =>
			event.currentTarget.parentElement?.querySelector<HTMLElement>(".queue-conflict")?.focus()}>
			{found ? "Review recorded item" : "Review host changes"}</button>}
		{retired && <>
			<p role="alert">The previous draft was deleted on the host. Your phone copy is still here.</p>
			<button className="secondary" onClick={() => ask("copy")}>Prepare separate draft</button>
		</>}
		{attempt && creating && !retired && !busy && !found && <p role="status">{receipt.value === null && !receipt.error ?
			attempt.pending ? "No receipt found. Review the unchanged item to retry the same approval." :
			"No receipt found. Retry unchanged to reuse the request ID. Changes create a separate draft." :
			receipt.error ? "Can’t check the previous save. Reconnect or refresh." : "Checking the previous save…"}</p>}
		{attempt?.pending && !found && !retired && !busy && receipt.value === null &&
			<button className="secondary" onClick={() => ask("copy")}>Prepare separate draft</button>}
		{(missing || error || expired || reason && (dirty || pending || !!item)) && <p role="alert">{missing || error ||
			(expired ? "Remove unavailable files and select them again." : reason)}</p>}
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
		{review && <Sheet title={pending ? "Keep work pending?" : "Approve this work?"} close={() => { if (!busy) dismiss(); }} actions={
			<button disabled={blocked || !!review.issues.length || !!review.preview?.panel?.active && consent !== review.identity}
				onClick={() => void submit(false, review)}>{pending ? "Save pending" : "Mark pending"}</button>}>
			<section className="review-layout">
				<p>{creating ? "New work item" : address.scope.owner + " · Revision " + version} · {pending ? "Saving keeps this item eligible for execution." :
					"Mark pending authorizes the host to run this exact brief. It may start immediately when eligible."}</p>
				{item?.raisedByAgent && <p>Proposed by {item.raisedByAgent.name} · {item.raisedByAgent.sessionId}</p>}
				<QueueReviewSummary review={review} host={host.label} attachments={
					<AttachmentRows files={review.brief.files} disabled={busy} preview={file =>
						local(file) ? open({ ...address, file: file.id, name: file.name }) : openSaved(file)} />
				} />
				{error && <p role="alert">{error}</p>}
				<WorkReadiness issues={review.issues} preview={review.preview} checked={consent === review.identity}
					disabled={blocked} consent={value => approve(value ? review.identity : "")} />
			</section>
			{viewer}
		</Sheet>}
	</Sheet>;
}

function HostCopy({ item, view }: { item: Item; view: Queue }) {
	return <section>
		<small>Host · {item.draft ? "Draft" : item.outcome || item.phase} · Revision {item.revision}</small>
		<strong>{item.title}</strong><p className="queue-brief" tabIndex={0}>{item.prompt}</p>
		<small>{view.lanes.find(l => l.id === item.laneId)?.name || item.laneId} · {item.settings?.workflowRef || "Default"}
			{" · "}{item.settings?.lead.agent} · {item.category}</small>
	</section>;
}

export function queueScope(project: string, draft: string) {
	return { project, instance: project, agent: project, form: "queue/" + draft, version: "1" };
}


export function useCreations(project: string) {
	return useView<{ draft: string; lane: string }[]>({ project, form: "queue-edit" }, "new", []);
}
