import { useEffect, useRef, useState, useSyncExternalStore, type RefObject, type ReactNode } from "react";
import { ChevronIcon, FileTextIcon, PaperclipIcon, PlusIcon, XIcon } from "../../packages/product-ui/src/icons";
import { ChatArrow } from "./ChatArrow";
import { HostError, type Conversation, type Excerpt, type FileScope, type PairedClient } from "./client";
import { checkLimits, documents, local, submitFiles, tooLong, validateSelection, type Address, type FileEntry, type Saved } from "./files";
import { sizeLabel, useEvidence, type LocalFile } from "./Evidence";
import { activeTurn, recorded } from "./conversation";
import { HeaderOptions } from "./Header";
import { Confirmation, Sheet } from "./Surface";
import { DraftField, useCommitView, useDraft, useSaveDrafts, useView } from "./Workspace";

export function dispose(address: Address, entries: FileEntry[]) {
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

class PhoneSaveError extends Error {
	constructor(field: "draft" | "request ID") {
		super("Couldn’t save the " + field + " on this phone.");
	}
}

function failure(error: unknown, files: FileEntry[] = []) {
	if (error instanceof PhoneSaveError) {
		const staged = files.filter(local).filter(file => file.staged).map(file => file.name);
		return error.message + " Your message was not sent." +
			(staged.length ? " Already staged on the host · " + staged.join(", ") : "");
	}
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

export function AttachmentRows<T extends FileEntry>({ files, preview, remove, disabled, checking, expired }: {
	files: T[]; preview: (file: T) => void; remove?: (file: T) => void;
	disabled?: boolean; checking?: boolean; expired?: boolean;
}) {
	return files.map((file, i) => {
		const label = file.name + " · " + (i + 1) + " of " + files.length + " · " + sizeLabel(file.bytes);
		const detail = local(file) ? checking ? "Checking access…" : expired ? "Check access" :
			file.staged ? "Staged on host" : "Ready" : "Saved on host";
		const id = local(file) ? file.id : file.path;
		return <div className="row file-chip" key={id} data-anchor={local(file) ? undefined : id}>
			<button className="ghost" aria-label={"Preview " + label + " · " + detail}
				disabled={disabled || local(file) && (checking || expired)}
				onClick={event => {
					event.currentTarget.focus({ preventScroll: true });
					preview(file);
				}}>
				<FileTextIcon /><span><bdi>{file.name}</bdi><small>{sizeLabel(file.bytes)} · {detail}</small></span>
				{!local(file) && <ChevronIcon direction="right" />}
			</button>
			{remove && <button className="ghost" disabled={disabled} aria-label={"Remove " + label}
				onClick={() => remove(file)}><XIcon /></button>}
		</div>;
	});
}

function usePicker(address: Address, files: FileEntry[], change: (files: FileEntry[]) => void, status: (value: boolean) => void) {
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
	return { pick, error, cancel: () => controller.current?.abort() };
}

export function AttachmentList({ files, address, preview, saved, change, disabled, checking, expired, pending, status, allowPick = true, stack }: {
	files: FileEntry[]; address: Address; preview: (file: LocalFile) => void; saved?: (file: Saved) => void; change: (files: FileEntry[]) => void;
	disabled: boolean; checking: boolean; expired: boolean; pending: boolean; status: (value: boolean) => void; allowPick?: boolean; stack?: boolean;
}) {
	const { pick, error, cancel } = usePicker(address, files, change, status);
	const rows = <AttachmentRows files={files} preview={file => local(file) ? preview({ ...address, file: file.id, name: file.name }) : saved?.(file)}
		disabled={disabled || pending} checking={checking} expired={expired} remove={file => {
			change(files.filter(f => f !== file));
			dispose(address, [file]);
		}} />;
	return <section className="attachments" aria-label="Attachments">
		{stack && files.length ? <div className="attachment-stack">{rows}</div> : rows}
		{pending ? <div className="row"><p role="status">Preparing files…</p>
			<button className="ghost" onClick={cancel}>Cancel</button></div> :
			allowPick && <button className="secondary" disabled={disabled || checking || expired || files.length >= 8} onClick={pick}>
				<PaperclipIcon />{error ? "Retry selection" : "Attach files"}{stack && files.length > 1 && <small aria-hidden="true">({files.length})</small>}</button>}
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
	interruptStatus?: string;
	target: string;
	recipient: string;
	feedback?: string;
	clearFeedback: () => void;
}
export async function digest(payload: string) {
	const bytes = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(payload));
	return Array.from(new Uint8Array(bytes)).join("-");
}

interface Props {
	controls?: ChatControls;
	client?: PairedClient; handle: string; scope: FileScope;
	disabled?: boolean;
	closed?: boolean;
}

export function FileComposer(props: Props) {
	return <Composer key={JSON.stringify([props.handle, props.scope])} {...props} />;
}

function Composer({ controls, client, handle, scope, disabled, closed }: Props) {
	const address = { handle, scope };
	const view = { project: scope.project, instance: scope.instance, agent: scope.owner,
		version: scope.version, form: scope.kind + "/" + scope.draft };
	const [draft, setDraft] = useDraft(view);
	const [files, change, currentFiles] = useView<FileEntry[]>(view, "files", []);
	const [attempt, save] = useView<{ id: string; hash: string; steer?: boolean } | undefined>(view, "intentId", undefined);
	const durable = useSaveDrafts();
	const commit = useCommitView<NonNullable<typeof attempt>>(view, "intentId");
	const [state, update] = useState<"checking" | "expired" | "ready">("checking");
	const [pending, picking] = useState(false);
	const [sending, lock] = useState(false);
	const [error, report] = useState("");
	const [expanded, expand] = useState(false);
	const [reviewing, review] = useState(false);
	const picker = usePicker(address, files, next => { change(next); report(""); }, picking);
	const [guiding, confirmGuidance] = useState<{ turn: string; client: PairedClient }>();
	useEffect(() => {
		if (!files.length && !controls?.quote && !closed) review(false);
		if (closed) expand(false);
	}, [files.length, controls?.quote, closed]);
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
	const prompt = draft.text;
	const quote = controls?.quote;
	const running = controls && activeTurn(controls.snapshot);
	const steerable = running && controls.snapshot.capabilities?.includes("steer");
	const busy = running || controls?.snapshot.controller === "busy";
	const label = busy ? "Queue message" : "Send message";
	useEffect(() => {
		if (guiding && (closed || disabled || guiding.client !== client || guiding.client.signal.aborted ||
			!steerable || guiding.turn !== running.id)) confirmGuidance(undefined);
	}, [guiding, closed, disabled, client, writable, steerable, running?.id]);
	function clear() {
		dispose(address, files);
		change(undefined);
		setDraft(undefined);
		save(undefined);
		controls?.removeQuote();
	}
	const selection = files.map(f => local(f) ? f.id : f.path);
	// Keep the hash compatible with saved Chat attempts.
	const payload = JSON.stringify([scope, prompt, "", "planning", "", selection, ...(quote ? [quote] : [])]);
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
			controls.echo({ id: attempt.id, text: "", steer: !!attempt.steer, status: "Message recorded" });
		});
		return () => { live = false; };
	}, [controls?.snapshot, sending, attempt, payload]);
	if (closed && !quote && !prompt && !files.length && !pending && !sending && !attempt) return null;
	const readOnly = !!closed;
	const oversized = tooLong(prompt, true, files);
	const blocked = oversized || readOnly || disabled || sending || pending || state !== "ready" || !writable ||
		!prompt.trim() && !files.length;
	async function send(steer = false) {
		const recovery = !!attempt?.steer;
		if (!client || active.current || (recovery ? !writable || disabled || !steer : blocked)) return;
		const controller = new AbortController();
		active.current = controller;
		controls?.clearFeedback();
		report("");
		lock(true);
		try {
			try { await durable(); }
			catch {
				if (!recovery) throw new PhoneSaveError("draft");
				report("Couldn’t save the draft on this phone. Guidance receipt not checked.");
				return;
			}
			const hash = await digest(payload);
			if (controller.signal.aborted || current.current !== payload) return;
			const retry = attempt?.hash === hash;
			if (recovery) {
				const { body } = await client.write("steerSessionConversationTurn",
					{ sessionId: scope.owner, clientMessageId: attempt.id, text: "", recoverOnly: true }, client.version, controller.signal);
				if (!body.providerTurnId) throw new Error("UNCERTAIN");
				if (controller.signal.aborted) return;
				if (retry && current.current === payload) clear();
				else save(undefined);
				controls?.echo({ id: attempt.id, text: "", steer: true, status: "Guidance accepted", activityId: body.activityId });
				return;
			}
			if (retry && steer) {
				report("Check the previous message in history before changing its delivery.");
				return;
			}
			const requestId = retry ? attempt.id : crypto.randomUUID();
			const echo = { id: requestId, text: prompt || "Attached files", quote, steer };
			const remember = async () => {
				try { await commit({ hash, id: requestId, steer }, controller.signal); }
				catch { throw new PhoneSaveError("request ID"); }
			};
			controls?.echo({ ...echo, status: "Sending…" });
			const result = await submitFiles(client, { ...address, files: structuredClone(files), prompt,
				chat: controls?.snapshot, quote, steer, beforeDelivery: remember, requestId }, entries => {
					if (!controller.signal.aborted) change(entries);
				}, controller.signal);
			if (controller.signal.aborted) return;
			if (current.current === payload) {
				clear();
				expand(false);
			} else save(undefined);
			controls?.echo({ ...echo, status: result.notice, activityId: result.activityId, turnId: result.turnId });
		} catch (error) {
			if (!controller.signal.aborted && error instanceof HostError && (steer ? steerRefused(error, recovery) :
				error.body?.code === "CHAT_EXCERPT_STALE")) save(undefined);
			controls?.echo();
			report(failure(error, currentFiles()));
		} finally {
			if (!client.signal.aborted) client.invalidate();
			active.current = null;
			lock(false);
		}
	}
	const recipient = controls?.recipient ?? scope.owner;
	const target = controls?.target ?? recipient;
	const count = [quote && "Quote", files.length ? files.length + (files.length === 1 ? " file" : " files") : ""].filter(Boolean).join(" · ");
	const validation = oversized ? chatLengthError : state === "expired" ? failure(new Error("STALE")) : picker.error;
	const delivery = error || (attempt && !sending ? "Previous attempt unconfirmed. Check the host before sending." : "");
	const status = [controls?.interruptStatus, delivery, validation].filter(Boolean).join(" ") || controls?.feedback;
	const guidanceReceipt = attempt?.steer && !sending &&
		<button disabled={!writable || disabled} onClick={() => send(true)}>Check guidance receipt</button>;
	const extras = <>
		{quote && <div className="row quoted"><blockquote>{quote.text}</blockquote>
			<button className="ghost" disabled={sending} aria-label="Remove quote" onClick={controls?.removeQuote}><XIcon /></button></div>}
		<AttachmentRows files={files} preview={file => {
			if (local(file)) open({ ...address, file: file.id, name: file.name });
		}} disabled={sending || pending} checking={state === "checking"} expired={state === "expired"} remove={file => {
			change(files.filter(f => f !== file));
			dispose(address, [file]);
			report("");
		}} />
	</>;
	const discard = <button className="secondary" disabled={sending || pending} onClick={() => confirmDiscard(true)}>Discard phone copy</button>;
	const composer = <section className={"reply" + (expanded ? " writing" : "")} aria-label="Reply">
		<div className="reply-context">
			{status && <p role={error || validation ? "alert" : "status"}>{status}</p>}
			{count && <button className="ghost included" aria-label={count + " · " + (files[0]?.name ?? quote?.text)} onClick={() => review(true)}>
				<strong>{count}</strong><span>{files[0]?.name ?? quote?.text}</span><ChevronIcon direction="right" />
			</button>}
			{guidanceReceipt}
			{sending && <button className="secondary" onClick={() => active.current?.abort()}>Cancel submission</button>}
			{pending && <button className="secondary" onClick={picker.cancel}>Preparing files… Cancel</button>}
		</div>
		<div className="reply-line">
			<button className="ghost" aria-label={picker.error ? "Retry selection" : "Attach files"}
				disabled={sending || pending || state !== "ready" || files.length >= 8} onClick={picker.pick}><PlusIcon /></button>
			<DraftField scope={view} editor={controls?.editor} submit={() => send()} label={"Message " + target}
				placeholder={"Message " + recipient} expanded={expanded} />
			<button className="chat-arrow" aria-label={(error && !attempt?.steer ? "Retry · " : "") + label}
				aria-busy={sending || pending} aria-description={status || undefined}
				disabled={blocked || attempt?.steer} onClick={() => send()}><ChatArrow /></button>
		</div>
	</section>;
	return <>
		{readOnly ? <button className="ghost" onClick={() => review(true)}>
			{attempt ? "Unconfirmed delivery" : "Unsent draft"} · View phone copy
		</button> : <>
			<HeaderOptions more>
				<button className="ghost" onClick={() => expand(true)}>Expand reply</button>
				{!attempt?.steer && steerable && !quote && <button className="ghost" aria-label="Steer current turn" disabled={blocked}
					onClick={() => client && confirmGuidance({ turn: running.id, client })}>Steer current turn</button>}
				{controls?.interrupt}
				{attempt?.steer && discard}
			</HeaderOptions>
			{expanded ? <Sheet title="Write reply" subtitle={target} close={() => expand(false)}>{composer}</Sheet> : composer}
		</>}
		{reviewing && (readOnly || count) && <Sheet title={readOnly ? "Phone copy" : "Included in reply"} close={() => review(false)}>
			{readOnly && <>
				<p>Chat is closed. Select unsent text to copy it or remove files below.</p>
				{status && <p role="status">{status}</p>}
				{prompt && <label>Select to copy<textarea readOnly value={prompt} /></label>}
			</>}
			{extras}
			{readOnly && <>{guidanceReceipt}{discard}</>}
		</Sheet>}
		{viewer}
		{guiding && !readOnly && <Confirmation title="Steer this turn?" disabled={blocked} confirmLabel="Send guidance"
			cancel={() => confirmGuidance(undefined)} confirm={() => {
				confirmGuidance(undefined);
				if (!steerable || running.id !== guiding.turn || client !== guiding.client || quote || blocked) report("The turn changed. Review your draft.");
				else void send(true);
			}}>
			Send this draft and any eligible queued messages, including those from Desktop or other devices, to the running agent now.
			<br />{target}
		</Confirmation>}
		{discarding && <Confirmation title="Discard phone copy?" confirmLabel="Discard" cancel={() => confirmDiscard(false)}
			confirm={() => { clear(); confirmDiscard(false); review(false); }}>
			Your unsaved edits and file selections will be lost. {attempt?.steer && "Guidance already delivered will stay on the host."}
		</Confirmation>}
	</>;
}
