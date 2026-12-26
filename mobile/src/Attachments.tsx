import { useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore, type RefObject, type ReactNode } from "react";
import { FileTextIcon, PaperclipIcon, XIcon } from "../../packages/product-ui/src/icons";
import { HostError, type Conversation, type Excerpt, type FileScope, type PairedClient } from "./client";
import { checkLimits, documents, local, submitFiles, tooLong, validateSelection, type Address, type FileEntry, type QueueItem } from "./files";
import { sizeLabel, useEvidence, type LocalFile } from "./Evidence";
import { activeTurn, recorded } from "./conversation";
import { Confirmation } from "./Surface";
import { DraftField, useDraft, useView } from "./Workspace";

function dispose(address: Address, entries: FileEntry[]) {
	for (const file of entries.filter(local)) void documents(address, "remove", file.id).catch(() => {});
}

const chatLengthError = "Shorten the message to 100 KiB or less, including file references.";

function steerRefused(error: HostError, recovery: boolean) {
	const code = error.body?.code ?? "";
	// Receipt lookup can prove a stored rejection. A failure to perform
	// the lookup itself says nothing about the original dispatch.
	if (["CHAT_NO_ACTIVE_TURN", "CHAT_INTERFACE_TRANSITION", "CHAT_TURN_NOT_STEERABLE",
		"CHAT_STEER_UNSUPPORTED", "CHAT_UNSUPPORTED_STEER_CONTENT", "CHAT_PROVIDER_REFUSED"].includes(code)) return true;
	return !recovery && (error.failure === "STALE" || ["CHAT_RESET_COMMAND_BLOCKED", "CHAT_STEER_TEXT_REQUIRED",
		"TASK_AGENT_READ_ONLY", "UPDATE_IN_PROGRESS", "SESSION_MODE_MISMATCH", "CHAT_CONTROLLER_NOT_READY",
		"CHAT_AUTH_REQUIRED"].includes(code));
}

function failure(error: unknown) {
	if (error instanceof Error && error.message === "STALE_QUOTE" ||
		error instanceof HostError && error.body?.code === "CHAT_EXCERPT_STALE")
		return "The quoted reply changed or is unavailable. Remove the quote or select it again.";
	if (error instanceof HostError && error.body?.code === "TASK_AGENT_READ_ONLY")
		return "This agent is read-only. Check its status before trying again.";
	if (error instanceof HostError && error.body?.code === "UPDATE_IN_PROGRESS")
		return "The host is updating. Try again when the update finishes.";
	if (error instanceof HostError && error.body?.code === "CHAT_RESET_COMMAND_BLOCKED")
		return "Reset commands can’t be sent in chat. Edit your draft and try again.";
	if (error instanceof HostError && error.body?.code === "CHAT_STEER_UNCERTAIN")
		return "Delivery uncertain. Check the guidance receipt before sending again.";
	if (error instanceof HostError && ["CHAT_NO_ACTIVE_TURN", "CHAT_STEER_UNSUPPORTED", "CHAT_TURN_NOT_STEERABLE"].includes(error.body?.code ?? ""))
		return "This turn can’t accept guidance. Review your draft before sending a new message.";
	if (error instanceof HostError && error.operation === "stageSessionAttachments" && error.status !== 413)
		return "File upload failed. Your message was not sent. Check access and try again.";
	if (error instanceof Error && error.message === "LENGTH" ||
		error instanceof HostError && error.operation === "sendSessionConversationMessage" && error.status === 413)
		return chatLengthError;
	if (error instanceof HostError && error.unsupported) return "Update AO on the host to use this operation.";
	if (error instanceof HostError && (error.status === 409 || error.failure === "STALE")) return "The destination changed. Refresh and review the draft before sending.";
	if (error instanceof HostError && error.status === 413 || error instanceof Error && error.message === "LIMIT")
		return "Choose up to 8 files, 50 MiB each and 100 MiB total, including saved files.";
	if (error instanceof Error && error.message === "STALE")
		return "File access expired. Remove the unavailable files and select them again.";
	if (error instanceof HostError && error.status >= 400 && error.status < 500)
		return "The host rejected this request. Check the brief, files and access.";
	return "Delivery uncertain. Check the destination before retrying. Staged files may already be on the host.";
}

export function AttachmentList({ files, address, preview, change, disabled, checking, expired, pending, status, allowPick = true }: {
	files: FileEntry[]; address: Address; preview: (file: LocalFile) => void; change: (files: FileEntry[]) => void;
	disabled: boolean; checking: boolean; expired: boolean; pending: boolean; status: (value: boolean) => void; allowPick?: boolean;
}) {
	const [error, report] = useState("");
	const controller = useRef<AbortController | null>(null);
	useEffect(() => () => controller.current?.abort(), []);
	async function pick() {
		if (controller.current) return;
		report("");
		const active = new AbortController();
		controller.current = active;
		status(true);
		try {
			const batch = await documents(address, "pick", undefined, active.signal);
			const next = [...files, ...batch];
			try { checkLimits(next); } catch (error) { dispose(address, batch); throw error; }
			if (active.signal.aborted) dispose(address, batch);
			else change(next);
		} catch (error) {
			if (error instanceof Error && error.message !== "CANCELLED")
				report(error.message === "LIMIT" ? failure(error) :
					"Couldn’t read this selection. Check permissions, empty files and file types. SVG is unsupported.");
		} finally {
			controller.current = null;
			status(false);
		}
	}
	return <section className="attachments" aria-label="Attachments">
		{files.map((file, i) => {
			const label = file.name + " · " + (i + 1) + " of " + files.length + " · " + sizeLabel(file.bytes);
			const detail = local(file) ? checking ? "Checking access…" : expired ? "Check access" :
				file.staged ? "Staged on host" : "Ready" : "Saved on host · Preview on Desktop";
			const content = <><FileTextIcon /><span><bdi>{file.name}</bdi><small>{sizeLabel(file.bytes)} · {detail}</small></span></>;
			return <div className="row file-chip" key={local(file) ? file.id : file.path}>
				{local(file) ? <button className="ghost" aria-label={"Preview " + label + " · " + detail}
					disabled={checking || expired || disabled || pending}
					onClick={() => preview({ ...address, file: file.id, name: file.name })}>{content}</button> :
					<div>{content}</div>}
				<button className="ghost" disabled={disabled || pending} aria-label={"Remove " + label} onClick={() => {
					change(files.filter(f => f !== file));
					dispose(address, [file]);
				}}><XIcon /></button>
			</div>;
		})}
		{pending ? <div className="row"><p role="status">Preparing files…</p>
			<button className="ghost" onClick={() => controller.current?.abort()}>Cancel</button></div> :
			allowPick && <button className="secondary" disabled={disabled || checking || expired || files.length >= 8} onClick={pick}>
				<PaperclipIcon />{error ? "Retry selection" : "Attach files"}</button>}
		{error && <p role="alert">{error}</p>}
	</section>;
}

const offline = () => () => {};
export interface Echo { id: string; activityId?: string; turnId?: string; text: string; steer: boolean; quote?: Excerpt; status: string }
interface ChatControls {
	snapshot: Conversation;
	quote?: Excerpt;
	removeQuote: () => void;
	editor: RefObject<HTMLTextAreaElement | null>;
	echo: (value?: Echo) => void;
	interrupt?: ReactNode;
	target: string;
}
async function digest(payload: string) {
	const bytes = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(payload));
	return Array.from(new Uint8Array(bytes)).join("-");
}

interface Props {
	controls?: ChatControls;
	client?: PairedClient; handle: string; scope: FileScope; item?: QueueItem; lane?: string;
	disabled?: boolean;
	closed?: boolean;
	onEdit?: (dirty: boolean) => void;
	onSaved?: (revision: number) => void;
	onDiscard?: () => void;
}

export function FileComposer(props: Props) {
	return <Composer key={JSON.stringify([props.handle, props.scope])} {...props} />;
}

function Composer({ controls, client, handle, scope, item, lane, disabled, closed, onEdit, onSaved, onDiscard }: Props) {
	const address = { handle, scope };
	const view = { project: scope.project, instance: scope.instance, agent: scope.owner,
		version: scope.version, form: scope.kind + "/" + scope.draft };
	const [draft, setDraft] = useDraft(view, item?.prompt);
	const [title, rename] = useView(view, "title", item?.title ?? "");
	const [taskType, choose] = useView<"planning" | "implementation">(view, "type", "planning");
	const [files, change] = useView<FileEntry[]>(view, "files", item?.attachments ?? []);
	const [attempt, save] = useView<{ id: string; hash: string; steer?: boolean } | undefined>(view, "intentId", undefined);
	const [state, update] = useState<"checking" | "expired" | "ready">("checking");
	const [pending, picking] = useState(false);
	const [sending, lock] = useState(false);
	const [error, report] = useState("");
	const [notice, inform] = useState("");
	const [guiding, confirmGuidance] = useState<string>();
	const [discarding, confirmDiscard] = useState(false);
	const active = useRef<AbortController | null>(null);
	const writable = useSyncExternalStore(client?.observeReadiness ?? offline, () => client?.writable ?? false);
	const { open, viewer } = useEvidence(view, client);
	const signature = JSON.stringify(files);
	useEffect(() => {
		let live = true;
		update("checking");
		validateSelection(address, files).then(() => { if (live) update("ready"); }, () => { if (live) update("expired"); });
		return () => { live = false; };
	}, [signature, client]);
	useEffect(() => () => active.current?.abort(), []);
	const chat = scope.kind === "chat";
	const queue = scope.kind === "queue";
	const laneId = lane ?? item?.laneId ?? "";
	const prompt = draft.text;
	const quote = controls?.quote;
	const running = controls && activeTurn(controls.snapshot);
	const steerable = running && controls.snapshot.capabilities?.includes("steer");
	const busy = running || controls?.snapshot.controller === "busy";
	const label = chat ? busy ? "Queue message" : "Send message" : queue ? "Save draft" : "Start task";
	// Capture unchanged fields too. On recovery the host may already be
	// showing a different revision, so its defaults no longer apply.
	useLayoutEffect(() => {
		if (!item || !onEdit || sending) return;
		const dirty = pending || prompt !== item.prompt || title !== (item.title ?? "") ||
			signature !== JSON.stringify(item.attachments ?? []);
		if (dirty) {
			setDraft(draft);
			rename(title);
			change(files);
		}
		onEdit(dirty);
	}, [onEdit, item, pending, sending, prompt, title, signature]);

	function clear() {
		dispose(address, files);
		change(undefined);
		save(undefined);
		setDraft(undefined);
		rename(undefined);
		controls?.removeQuote();
	}
	const selection = files.map(f => local(f) ? f.id : f.path);
	const payload = JSON.stringify([scope, prompt, title, taskType, laneId, selection, ...(quote ? [quote] : [])]);
	const current = useRef(payload);
	current.current = payload;
	// A receipt can arrive through history after cancellation or recreation.
	// Compare the editable copy again after hashing, including the quote and file identities.
	useEffect(() => {
		if (!controls || sending || !attempt || !recorded(controls.snapshot, attempt.id)) return;
		let live = true;
		void digest(payload).then(hash => {
			if (!live || active.current) return;
			if (hash === attempt.hash && current.current === payload) clear();
			else save(undefined);
			report("");
			inform("Message recorded");
			controls.echo();
		});
		return () => { live = false; };
	}, [controls?.snapshot, sending, attempt, payload]);
	if (closed && !quote && !prompt && !files.length && !pending && !sending) return null;
	const readOnly = !!closed || !!onDiscard;
	const oversized = tooLong(prompt, chat, files);
	const blocked = oversized || readOnly || disabled || sending || pending || state !== "ready" || !writable ||
		!prompt.trim() && !(chat && files.length) || (queue && (!laneId || !item && !title.trim()));
	async function send(steer = false) {
		const recovery = !!attempt?.steer;
		if (!client || active.current || (recovery ? !writable || !steer : blocked)) return;
		const controller = new AbortController();
		active.current = controller;
		report("");
		inform("");
		lock(true);
		try {
			const hash = await digest(payload);
			if (controller.signal.aborted) return;
			const retry = attempt?.hash === hash;
			if (recovery) {
				const { body } = await client.write("steerSessionConversationTurn",
					{ sessionId: scope.owner, clientMessageId: attempt.id, text: "", recoverOnly: true }, client.version, controller.signal);
				if (!body.providerTurnId) throw new Error("UNCERTAIN");
				if (controller.signal.aborted) return;
				if (retry && current.current === payload) clear();
				else save(undefined);
				inform("Guidance accepted");
				return;
			}
			if (retry && steer) {
				report("Check the previous message in history before changing its delivery.");
				return;
			}
			const requestId = retry ? attempt.id : crypto.randomUUID();
			const echo = { id: requestId, text: prompt || "Attached files", quote, steer };
			const remember = () => save({ hash, id: requestId, steer });
			if (!chat) remember();
			controls?.echo({ ...echo, status: "Sending…" });
			const result = await submitFiles(client, { ...address, files: structuredClone(files), prompt, title, laneId, taskType,
				chat: controls?.snapshot, quote, steer, beforeDelivery: remember, requestId, retry, edit: !!item }, entries => {
					if (!controller.signal.aborted) change(entries);
				}, controller.signal);
			if (controller.signal.aborted) return;
			if (!chat || current.current === payload) clear();
			else save(undefined);
			controls?.echo({ ...echo, status: result.notice, activityId: result.activityId, turnId: result.turnId });
			if (result.revision !== undefined) onSaved?.(result.revision);
			else inform(result.notice);
		} catch (error) {
			if (controller.signal.aborted) {
				controls?.echo();
				report(failure(error));
				return;
			}
			if (error instanceof HostError && (steer ? steerRefused(error, recovery) :
				error.body?.code === "CHAT_EXCERPT_STALE")) save(undefined);
			controls?.echo();
			report(failure(error));
		} finally {
			if (!client.signal.aborted) client.invalidate();
			active.current = null;
			lock(false);
		}
	}
	return <section className={"composer" + (controls ? " reply" : "")}>
		<fieldset disabled={sending && !controls}>
			{!controls && <legend>{chat ? "Reply" : queue ? "Queue draft" : "New task"}</legend>}
			{closed && <p role="status">Chat is closed. Select unsent text to copy it or remove files below.</p>}
			<small className="recipient">{controls ? controls.target : scope.project || "General Chat"}{chat && " / " + scope.owner}
				{(item || onDiscard) && " · Revision " + scope.version}</small>
			{queue && <label>Title<input value={title} readOnly={readOnly} maxLength={120} onChange={e => rename(e.target.value)} /></label>}
			{scope.kind === "launch" && <label>Task type<select value={taskType}
				onChange={e => choose(e.target.value === "planning" ? "planning" : "implementation")}>
				<option value="planning">Planning</option><option value="implementation">Implementation</option>
			</select><small>Chat with project defaults</small></label>}
			{quote && <div className="row quoted"><blockquote>{quote.text}</blockquote>
				<button className="ghost" disabled={sending} aria-label="Remove quote" onClick={controls?.removeQuote}><XIcon /></button></div>}
			<DraftField scope={view} editor={controls?.editor} submit={controls && (() => send())} readOnly={readOnly} original={item?.prompt} label={chat ? "Message" : "Brief"} />
			<AttachmentList address={address} files={files} preview={open} allowPick={!readOnly} disabled={sending} pending={pending} status={picking}
				checking={state === "checking"} expired={state === "expired"} change={next => { change(next); report(""); }} />
		</fieldset>
		{viewer}
		{guiding && <Confirmation title="Steer this turn?" confirmLabel="Send guidance"
			cancel={() => confirmGuidance(undefined)} confirm={() => {
				confirmGuidance(undefined);
				if (!steerable || running.id !== guiding || quote || blocked) report("The turn changed. Review your draft.");
				else void send(true);
			}}>
			Send this draft and any eligible queued messages, including those from Desktop or other devices, to the running agent now.
		</Confirmation>}
		{oversized && <p role="alert">{chat ? chatLengthError : "Shorten the text to 100 KiB or less."}</p>}
		{(readOnly || attempt?.steer) && <>
			<button className="secondary" disabled={sending || pending} onClick={() => confirmDiscard(true)}>Discard phone copy</button>
			{discarding && <Confirmation title="Discard phone copy?" confirmLabel="Discard" cancel={() => confirmDiscard(false)}
				confirm={() => { clear(); confirmDiscard(false); onDiscard?.(); }}>
				Your unsaved edits and file selections will be lost. {attempt?.steer && "Guidance already delivered will stay on the host."}
			</Confirmation>}
		</>}
		{state === "expired" && <p role="alert">{failure(new Error("STALE"))}</p>}
		{error && <p role="alert">{error}</p>}
		{notice && <p role="status">{notice}</p>}
		{!writable && <small>Waiting for a verified connection. Your draft stays here.</small>}
		{attempt && !error && !sending && <small>Previous attempt unconfirmed. Check the host before sending.</small>}
		{sending ? <div className="row"><p role="status">Submitting…</p>
			<button className="ghost" onClick={() => active.current?.abort()}>Cancel</button></div> :
			<div className="send-actions">
				{controls?.interrupt}
				{attempt?.steer ? <button disabled={!writable || disabled} onClick={() => send(true)}>Check guidance receipt</button> :
					steerable && !quote && <button className="secondary" aria-label="Steer current turn" disabled={blocked}
						onClick={() => confirmGuidance(running.id)}>Steer</button>}
				<button disabled={blocked || attempt?.steer} onClick={() => send()}>{error && !attempt?.steer && "Retry · "}{label}</button>
			</div>}
	</section>;
}
