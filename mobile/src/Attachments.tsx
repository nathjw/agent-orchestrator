import { BusyIcon } from "./BusyIcon";
import { Maximize2, MoreHorizontal } from "lucide-react";
import type { Reviewer } from "./reviewers";
import type { Uploads } from "./PromptFiles";
import { useContext, useEffect, useLayoutEffect, useRef, useState, type RefObject, type ReactNode } from "react";
import { ActionRow, FileIcon } from "./ActionRow";
import { ChevronIcon, PaperclipIcon, PlusIcon, XIcon } from "../../packages/product-ui/src/icons";
import { ChatArrow } from "./ChatArrow";
import { conversationPageLimit, HostError, StaleWrite, type Session, type Conversation, type Excerpt, type FileScope, type PairedClient } from "./client";
import { checkLimits, documents, local, submitFiles, tooLong, validateSelection, type Address, type FileEntry, type Saved } from "./files";
import { sizeLabel, useEvidence, type LocalFile } from "./Evidence";
import { activeTurn, ChatChanged, recorded, type DraftQuote } from "./conversation";
import { useWriteState } from "./discovery";
import { compactBlock, requestCompact, unsupported, useCommands } from "./ChatCommands";
import { Connection, connectionProgress, HeaderOptions, useChatMenu } from "./Header";
import { TaskWarning, useDelayedNotice } from "./Status";
import { Confirmation, Sheet } from "./Surface";
import { DraftField, useCommitView, useDraft, useSaveDrafts, useView } from "./Workspace";

export function dispose(address: Address, entries: FileEntry[]) {
	for (const file of entries.filter(local)) void documents(address, "remove", file.id).catch(() => {});
}

const chatLengthError = "Shorten the message to 100 KiB or less, including file references.";

function reviewChanged(error: unknown) {
	return error instanceof HostError && error.operation === "sendReviewerConversationMessage" &&
		error.status === 409 && error.body?.code === "CHAT_REVIEW_CHANGED";
}

// Send can append this reply and then fail dispatching an older queued
// prompt. Only retire the ID for failures known to precede recording.
function messageRefused(error: unknown) {
	return error instanceof HostError && (reviewChanged(error) || [401, 403, 413].includes(error.status) ||
		["INVALID_BODY", "CHAT_MESSAGE_EMPTY", "CHAT_APPROVAL_UNCONFIRMED", "TASK_AGENT_READ_ONLY", "UPDATE_IN_PROGRESS",
			"ROUTE_NOT_FOUND", "NOT_IMPLEMENTED"].includes(error.body?.code ?? ""));
}

function steerRefused(error: HostError) {
	const code = error.body?.code ?? "";
	// Receipt lookup can prove a stored rejection. A failure to perform
	// the lookup itself says nothing about the original dispatch.
	return ["CHAT_NO_ACTIVE_TURN", "CHAT_INTERFACE_TRANSITION", "CHAT_TURN_NOT_STEERABLE",
		"CHAT_STEER_UNSUPPORTED", "CHAT_UNSUPPORTED_STEER_CONTENT", "CHAT_PROVIDER_REFUSED"].includes(code);
}

class PhoneSaveError extends Error {
	constructor(field: "draft" | "request ID") {
		super("Couldn’t save the " + field + " on this phone.");
	}
}

function failure(error: unknown, files: FileEntry[] = [], dispatched = false) {
	if (!dispatched && conversationPageLimit(error))
		return "Couldn’t verify the conversation. Refresh and try sending again.";
	if (error instanceof ChatChanged) {
		switch (error.reason) {
			case "branch": return "The conversation or branch changed. Review the current chat before sending.";
			case "recipient": return "The recipient changed. Reopen the intended chat before sending.";
			case "access": return "This agent can’t accept messages. Check its status and your access.";
			case "closed": return "This chat isn’t accepting messages. Check the conversation on the host.";
		}
	}
	if (error instanceof StaleWrite) return "Couldn’t verify this chat. Check the connection and try again.";
	if (error instanceof HostError && [401, 403].includes(error.status))
		return "Permission denied. Check your access on the host before sending.";
	if (error instanceof PhoneSaveError) {
		const staged = files.filter(local).filter(file => file.staged).map(file => file.name);
		return error.message + " Your message was not sent." +
			(staged.length ? " Already staged on the host · " + staged.join(", ") : "");
	}
	if (error instanceof Error && error.message === "STALE_QUOTE" ||
		error instanceof HostError && ["CHAT_EXCERPT_STALE", "CHAT_EXCERPT_INVALID"].includes(error.body?.code ?? ""))
		return "The quoted reply changed or is unavailable. Remove the quote or select it again.";
	if (error instanceof HostError && error.body?.code === "CHAT_APPROVAL_UNCONFIRMED")
		return "Confirm permissions in Desktop before sending. Your draft is saved on this phone.";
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
	if (error instanceof HostError && error.operation === "stageSessionAttachments" && error.failure === "STALE")
		return "File access expired. Remove the unavailable files and select them again.";
	if (error instanceof HostError && error.operation === "stageSessionAttachments" && error.status !== 413)
		return "File upload failed. Your message was not sent. Check access and try again.";
	if (error instanceof Error && error.message === "LENGTH" ||
		error instanceof HostError && error.operation === "sendSessionConversationMessage" && error.status === 413)
		return chatLengthError;
	if (error instanceof HostError && error.unsupported && !(dispatched && error.failure === "INCOMPATIBLE"))
		return "Update AO on the host to use this operation.";
	if (error instanceof HostError && error.status === 413 || error instanceof Error && error.message === "LIMIT")
		return "Choose up to 8 files, 50 MiB each and 100 MiB total, including saved files.";
	if (error instanceof Error && error.message === "STALE")
		return "File access expired. Remove the unavailable files and select them again.";
	if (error instanceof HostError && error.status >= 400 && error.status < 500 && (!dispatched || messageRefused(error)))
		return "The host refused this request. Check the conversation and your access.";
	if (!dispatched) return "Message not sent. Check the connection and try again.";
	return "Delivery uncertain. Check the conversation before retrying.";
}

export type SavedDownload = (file: Saved, close?: () => void) => ReactNode;

export function AttachmentRows<T extends FileEntry>({ files, preview, download, remove, disabled, checking, expired }: {
	files: T[]; download?: SavedDownload; preview: (file: T) => void; remove?: (file: T) => void;
	disabled?: boolean; checking?: boolean; expired?: boolean;
}) {
	const [menu, show] = useState<string>();
	const progress = useDelayedNotice(checking ? "Checking access…" : undefined);
	const rows = files.map((file, i) => {
		const label = file.name + " · " + (i + 1) + " of " + files.length + " · " + sizeLabel(file.bytes);
		const detail = local(file) ? checking ? progress : expired ? "Check access" :
			file.staged ? "Staged on host" : "Ready" : "Saved on host";
		const suffix = detail ? " · " + detail : "";
		const id = local(file) ? file.id : file.path;
		const save = !local(file) && download?.(file);
		return <div className="file-chip" key={id} data-anchor={local(file) ? undefined : id}>
			<ActionRow chevron={!save} icon={<FileIcon path={file.name} />} aria-label={"Preview " + label + suffix}
				disabled={disabled || local(file) && (checking || expired)}
				onClick={event => {
					event.currentTarget.focus({ preventScroll: true });
					preview(file);
				}}>
				<bdi>{file.name}</bdi><small>{sizeLabel(file.bytes)}{suffix}</small>
			</ActionRow>
			{save}
			{save && remove && !local(file) && <>
				<button type="button" className="ghost file-overflow" aria-label={"File actions for " + label}
					onClick={() => show(id)}><MoreHorizontal /></button>
				{menu === id && <Sheet panel="files" title="File actions" close={() => show(undefined)}>
					<div className="panel-list">
						{download?.(file, () => show(undefined))}
						<button type="button" className="ghost" disabled={disabled} aria-label={"Remove " + label}
							onClick={() => { show(undefined); remove(file); }}><XIcon />Remove</button>
					</div>
				</Sheet>}
			</>}
			{remove && <button type="button" className="ghost file-remove" disabled={disabled} aria-label={"Remove " + label}
				onClick={() => remove(file)}><XIcon /></button>}
		</div>;
	});
	return remove ? rows : <div className="action-list">{rows}</div>;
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
			try { checkLimits(next, address.scope.kind === "review"); } catch (error) { dispose(address, batch); throw error; }
			if (active.signal.aborted) dispose(address, batch);
			else change(next);
		} catch (error) {
			if (error instanceof Error && error.message !== "CANCELLED")
				report(error.message === "IMAGES" ? "Attach PNG, JPEG, GIF or WebP images up to 10 MiB each and 25 MiB in total." : error.message === "LIMIT" ? failure(error) :
					"Couldn’t read this selection. Check permissions, empty files and file types. SVG is unsupported.");
		} finally {
			controller.current = null;
			status(false);
		}
	}
	return { pick, error, cancel: () => controller.current?.abort() };
}

export function AttachmentList({ files, address, preview, saved, download, change, disabled, checking, expired, pending, status, allowPick = true, stack }: {
	files: FileEntry[]; address: Address; preview: (file: LocalFile) => void; saved?: (file: Saved) => void; download?: SavedDownload; change: (files: FileEntry[]) => void;
	disabled: boolean; checking: boolean; expired: boolean; pending: boolean; status: (value: boolean) => void; allowPick?: boolean; stack?: boolean;
}) {
	const { pick, error, cancel } = usePicker(address, files, change, status);
	const rows = <AttachmentRows files={files} download={download} preview={file => local(file) ? preview({ ...address, file: file.id, name: file.name, bytes: file.bytes, mimeType: file.mimeType }) : saved?.(file)}
		disabled={disabled || pending} checking={checking} expired={expired} remove={file => {
			change(files.filter(f => f !== file));
			dispose(address, [file]);
		}} />;
	return <section className="attachments" aria-label="Attachments">
		{stack && files.length ? <div className="attachment-stack">{rows}</div> : rows}
		{pending ? <div className="row"><p role="status">Preparing files…</p>
			<button className="ghost" onClick={cancel}>Cancel</button></div> :
			allowPick && <button className="secondary" aria-label={error ? "Retry selection" : "Attach files"} disabled={disabled || checking || expired || files.length >= 8} onClick={pick}>
				<PaperclipIcon />{error ? "Retry selection" : "Attach files"}{stack && files.length > 1 && <small aria-hidden="true">({files.length})</small>}</button>}
		{error && (address.scope.kind === "launch" ? <TaskWarning>{error}</TaskWarning> : <p role="alert">{error}</p>)}
	</section>;
}

export interface Echo { id: string; activityId?: string; turnId?: string; text: string; queued?: boolean; files?: { type: string; name: string; mimeType: string }[]; quote?: Excerpt; status: string }
interface ChatControls {
	reviewer?: Reviewer;
	snapshot: Conversation;
	row: Session;
	lead: Session;
	quote?: DraftQuote;
	removeQuote: () => void;
	editor: RefObject<HTMLTextAreaElement | null>;
	echo: (value?: Echo) => void;
	interrupt?: ReactNode;
	interruptStatus?: string;
	compactRequest: (update?: Conversation | "accepted") => void;
	compacting: boolean;
	target: string;
	recipient: string;
	feedback?: string;
	clearFeedback: () => void;
}
export async function digest(payload: string) {
	const bytes = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(payload));
	return Array.from(new Uint8Array(bytes)).join("-");
}

type Intent = { id: string; hash: string; paths?: string[]; steer?: boolean };

interface Props {
	opening?: {
		editor: ChatControls["editor"]; send: () => void; sending: boolean; locked: boolean; retry: boolean; progress?: string;
	};
	controls?: ChatControls;
	client?: PairedClient; handle: string; scope: FileScope;
	disabled?: boolean;
	closed?: boolean;
}

export function composerView(scope: FileScope) {
	return { project: scope.project, instance: scope.instance, agent: scope.owner,
		version: scope.version, form: scope.kind + "/" + scope.draft };
}

export function FileComposer(props: Props) {
	return <Composer key={JSON.stringify([props.handle, props.scope])} {...props} />;
}

function Composer({ opening, controls, client, handle, scope, disabled, closed }: Props) {
	const address = { handle, scope };
	const view = composerView(scope);
	const [draft, setDraft, currentDraft] = useDraft(view);
	const [, rememberUploads, uploads] = useView<Uploads[]>(view, "sentFiles", []);
	const [files, change, currentFiles] = useView<FileEntry[]>(view, "files", []);
	// Save the reviewed payload hash in the same draft patch as the staged
	// files. This is not an attempt until the separate intent checkpoint.
	const [stage, saveStage] = useView<{ stagedHash: string } | undefined>(view, "form", undefined);
	const [attempt, save, currentAttempt] = useView<Intent | undefined>(view, "intentId", undefined);
	const [savedGuidance, saveGuidance] = useView<Intent | undefined>(view, "guidanceReceipt", undefined);
	const guidance = attempt?.steer ? attempt : savedGuidance;
	const durable = useSaveDrafts();
	const commit = useCommitView<Intent>(view, "intentId");
	const [state, update] = useState<"checking" | "expired" | "ready">(files.length ? "checking" : "ready");
	const [pending, picking] = useState(false);
	const [delivering, lock] = useState(false);
	const sending = delivering || !!opening?.sending;
	const pressedAction = useRef<string | undefined>(undefined);
	const [error, report] = useState("");
	const [expanded, expand] = useState(false);
	const menu = useChatMenu();
	const { phase } = useContext(Connection);
	const resume = useRef(false);
	useLayoutEffect(() => {
		if (!expanded && resume.current) {
			resume.current = false;
			(controls?.editor ?? opening?.editor)?.current?.focus({ preventScroll: true });
		}
	}, [expanded]);
	const [reviewing, review] = useState(false);
	function replaceSelection(next: FileEntry[] | undefined) {
		if (scope.kind === "chat") saveStage(undefined);
		change(next);
	}
	const picker = usePicker(address, files, next => { replaceSelection(next); report(""); }, picking);
	useEffect(() => {
		if (!files.length && !controls?.quote && !closed) review(false);
		if (closed) expand(false);
	}, [files.length, controls?.quote, closed]);
	const [discarding, confirmDiscard] = useState(false);
	const active = useRef<AbortController | null>(null);
	const writable = useWriteState(client) === "ready";
	const { open, viewer } = useEvidence(view, client);
	const signature = JSON.stringify(files);
	useEffect(() => {
		if (!files.length) { update("ready"); return; }
		let live = true;
		update("checking");
		validateSelection(address, files).then(() => { if (live) update("ready"); }, () => { if (live) update("expired"); });
		return () => { live = false; };
	}, [signature, client]);
	useLayoutEffect(() => () => active.current?.abort(new StaleWrite("chat")), [client, disabled, closed]);
	const prompt = draft.text;
	// Selection and scroll changes are saved separately from text edits.
	// Retyping an identical command still creates a new intent.
	const revision = useRef(0);
	const quote = controls?.quote;
	const running = controls && activeTurn(controls.snapshot);
	const busy = running || controls?.snapshot.controller === "busy";
	const chat = controls?.snapshot;
	const command = prompt.trim() === "/compact";
	const [requesting, request] = useState(false);
	const [refused, refuse] = useState<{ client: PairedClient; model?: string; reason: string }>();
	const [uncertain, markCompact] = useView<{ sequence: number; compactedAt?: string | null } | undefined>(view, "compactPending", undefined);
	const progressing = controls?.compacting;
	useEffect(() => {
		if (!uncertain || !chat || disabled || !writable || requesting) return;
		// The rendered page can lag the last preflight read. Only newer facts
		// can confirm progress after a lost reply.
		if (chat.latestSequence < uncertain.sequence) return;
		const settled = chat.compactedAt && Date.parse(chat.compactedAt) > (uncertain.compactedAt ? Date.parse(uncertain.compactedAt) : 0);
		if (settled || chat.activities.some(a =>
			a.sequence > uncertain.sequence && ["compaction", "compaction.started"].includes(String(a.detail?.event)))) markCompact(undefined);
	}, [chat, uncertain, disabled, writable, requesting]);
	// Review compaction has no expected run or branch guard. It must
	// never fall through to a reviewer message or the worker endpoint.
	const unavailable = scope.kind !== "chat" ? "Compaction is unavailable in reviewer chat." :
		refused && refused.client === client && refused.model === chat?.settings?.model ? refused.reason : chat && unsupported(chat);
	const available = !closed && !disabled && writable && !sending && !requesting && chat;
	const commands = useCommands(prompt, controls?.editor, available && scope.kind === "chat" ? client : undefined,
		chat, !!available && !unavailable, () => send(),
		text => setDraft({ text, start: text.length, end: text.length, top: 0, direction: "none" }));
	const label = command ? "Compact conversation" : opening?.retry ? "Retry first message" : busy ? "Queue message" : "Send message";
	function clearDraft() {
		dispose(address, files);
		replaceSelection(undefined);
		setDraft(undefined);
		controls?.removeQuote();
	}
	const selection = files.map(f => local(f) ? f.id : f.path);
	// Keep the hash compatible with saved Chat attempts.
	const payload = JSON.stringify([scope, prompt, "", "planning", "", selection, ...(quote ? [quote] : [])]);
	const current = useRef(payload);
	current.current = payload;
	// A text edit keeps the file selection. Once its send is confirmed,
	// reverting that edit must start a new send, even after a restart.
	function retireStage(id: string) {
		if (currentFiles().some(f => local(f) && f.bound === id)) saveStage(undefined);
	}
	// History and explicit lookup confirm the same receipt. Only remove the
	// matching phone copy, and never retire a separate send's request ID.
	function confirmReceipt(receipt: Intent, hash: string) {
		if (receipt.hash === hash && current.current === payload) clearDraft();
		else retireStage(receipt.id);
		if (receipt === savedGuidance) saveGuidance(undefined);
		else save(undefined);
	}
	useEffect(() => {
		if (!controls || sending) return;
		const receipt = [attempt, savedGuidance].find(item => item && recorded(controls.snapshot, item.id));
		if (!receipt) return;
		let live = true;
		void digest(payload).then(hash => {
			if (!live || active.current) return;
			confirmReceipt(receipt, hash);
			if (!attempt || receipt === attempt) report("");
			controls.echo({ id: receipt.id, text: "", status: "Message recorded" });
		});
		return () => { live = false; };
	}, [controls?.snapshot, sending, attempt, savedGuidance, payload]);
	if (closed && !quote && !prompt && !files.length && !pending && !sending && !attempt && !savedGuidance) return null;
	const readOnly = !!closed;
	const imagesUnavailable = scope.kind === "review" && !controls?.snapshot.capabilities?.includes("images");
	const oversized = tooLong(prompt, !opening && scope.kind !== "review", files);
	const reason = command && (!chat ? "Start a conversation before compacting." : unavailable || compactBlock(chat) ||
		(pending ? "Wait for file preparation to finish before compacting." :
			files.length || quote ? "Remove files and quotes before compacting." :
			attempt || savedGuidance ? "Check the previous delivery before compacting." :
			disabled || !writable ? "Reconnect and refresh this chat before compacting." : ""));
	const receiptBlocked = pending || !writable || disabled;
	const blocked = requesting || commands.composing || oversized || imagesUnavailable && !!files.length || readOnly || disabled || sending || pending || state !== "ready" || !writable ||
		!prompt.trim() && (!!opening || !files.length);
	async function compact() {
		if (!client || !controls || !chat || active.current || reason || blocked) return;
		const controller = new AbortController();
		active.current = controller;
		request(true);
		report("");
		controls.clearFeedback();
		let dispatched = false;
		const submitted = revision.current;
		const unchanged = () => revision.current === submitted && currentDraft().text === prompt && current.current === payload;
		try {
			await durable();
			const problem = await requestCompact(client, scope, controls.lead, controls.row, chat, controller.signal, unchanged, verified => {
				dispatched = true;
				controls.compactRequest(verified);
				markCompact({ sequence: verified.latestSequence, compactedAt: verified.compactedAt });
			});
			if (problem) { report(problem); return; }
			controls.compactRequest("accepted");
			markCompact(undefined);
			if (unchanged()) {
				resume.current = false;
				controls.editor.current?.blur();
				setDraft(undefined);
				expand(false);
			}
		} catch (error) {
			controls.compactRequest();
			if (error instanceof HostError && error.operation === "compactSessionConversation" && error.unsupported) {
				markCompact(undefined);
				refuse({ client, model: chat.settings?.model, reason: "Update AO on the host to compact this chat." });
			} else if (!dispatched) {
				report(error instanceof ChatChanged ? failure(error) : "Couldn’t verify this chat. Refresh before compacting.");
			} else if (error instanceof HostError && error.status >= 400 && error.status < 500 && error.status !== 408) {
				markCompact(undefined);
				const code = error.body?.code;
				if (code === "CHAT_COMPACTION_UNSUPPORTED") {
					refuse({ client, model: chat.settings?.model, reason: "This agent cannot compact its history." });
				} else if (code === "CHAT_COMPACTION_TARGET_CHANGED") {
					report("The conversation or branch changed. Refresh before compacting.");
				} else report(code === "CHAT_COMPACTION_BUSY" ? "Finish or stop the current turn before compacting." :
					code === "CHAT_PROVIDER_REFUSED" && typeof error.body?.message === "string" ? error.body.message :
					"Compaction refused. Check the conversation and your access.");
			}
			// After a lost response only the next verified snapshot can
			// show progress. Never retry on reconnect or infer a token delta.
		} finally {
			active.current = null;
			request(false);
			if (!client.signal.aborted) client.invalidate();
		}
	}
	async function send(checkReceipt = false) {
		if (!checkReceipt) {
			if (commands.composing || requesting || sending || closed) return;
			if (command) return compact();
			if (controls && /^\/(new|clear|btw|daybreak)(?:\s|$)/i.test(prompt.trim())) {
				report("This AO command isn’t available on Android.");
				return;
			}
			if (commands.complete()) return;
		}
		if (opening) {
			if (!blocked) {
				// Launch status and receipt recovery are in the inline editor.
				expand(false);
				opening.send();
			}
			return;
		}
		const recovery = checkReceipt ? guidance : undefined;
		if (!client || active.current || (checkReceipt ? !recovery : attempt?.steer)) return;
		if (recovery ? receiptBlocked : blocked) return;
		const controller = new AbortController();
		active.current = controller;
		controls?.clearFeedback();
		report("");
		lock(true);
		const guard = client.guard(scope.project, [scope.owner, controls?.lead.id ?? scope.owner]);
		let committed: Intent | undefined;
		let dispatched = false;
		try {
			try { await durable(); }
			catch {
				if (!recovery) throw new PhoneSaveError("draft");
				report("Couldn’t save the draft on this phone. Guidance receipt not checked.");
				return;
			}
			const hash = await digest(payload);
			if (controller.signal.aborted) return;
			const retry = attempt?.hash === hash;
			if (recovery) {
				if (scope.kind === "review") return;
				const { body } = await client.write("steerSessionConversationTurn",
					{ sessionId: scope.owner, clientMessageId: recovery.id, text: "", recoverOnly: true }, guard, controller.signal);
				if (!body.providerTurnId) throw new Error("UNCERTAIN");
				if (controller.signal.aborted) return;
				confirmReceipt(recovery, hash);
				controls?.echo({ id: recovery.id, text: "", status: "Guidance accepted", activityId: body.activityId });
				return;
			}
			if (savedGuidance?.hash === hash) {
				report("Edit the message to send a separate reply. Earlier guidance is still unconfirmed.");
				return;
			}
			const bound = files.length && local(files[0]) ? files[0].bound : undefined;
			const reuse = bound && stage?.stagedHash === hash && files.every(f => local(f) && f.bound === bound && f.staged);
			const requestId = retry ? attempt.id : reuse ? bound : crypto.randomUUID();
			const echo = { id: requestId, text: prompt || "Attached files", quote, queued: !!busy,
				files: files.map(({ name, mimeType }) => ({ type: "file", name, mimeType })) };
			const remember = async (paths: string[]) => {
				committed = { hash, id: requestId };
				if (paths.length) {
					// The preview cache is evictable. Keep the exact ordered footer
					// with the intent even if a later edit replaces the draft paths.
					committed.paths = paths;
					const staged = files.map(({ name, mimeType }, i) => ({ name, path: paths[i], mimeType }));
					rememberUploads([...uploads().filter(entry => entry.id !== requestId).slice(-11),
						{ id: requestId, length: prompt.length, files: staged }]);
				}
				try { await commit(committed, controller.signal); }
				catch { throw new PhoneSaveError("request ID"); }
			};
			controls?.echo({ ...echo, status: "Sending…" });
			const result = await submitFiles(client, {
				...address, files: structuredClone(files), prompt, chat: controls?.snapshot, lead: controls?.lead, reviewer: controls?.reviewer, quote,
				beforeDelivery: remember, dispatched: () => { dispatched = true; }, requestId, retryPaths: retry ? attempt.paths : undefined,
			}, entries => {
				if (controller.signal.aborted) return;
				if (entries.every(f => local(f) && f.bound === requestId)) saveStage({ stagedHash: hash });
				change(entries);
			}, controller.signal, guard);
			if (controller.signal.aborted) return;
			if (current.current === payload) {
				clearDraft();
				expand(false);
			} else retireStage(requestId);
			if (currentAttempt() === (committed ?? attempt)) save(undefined);
			controls?.echo({ ...echo, status: result.notice, queued: result.queued, turnId: result.turnId });
		} catch (error) {
			// Only retire this attempt. A refused retry cannot settle an earlier
			// ambiguous dispatch, even when both used the same clientMessageId.
			if (committed && currentAttempt() === committed && (!dispatched || messageRefused(error))) save(attempt);
			if (recovery && error instanceof HostError && steerRefused(error)) {
				if (recovery === savedGuidance) saveGuidance(undefined);
				else save(undefined);
			}
			controls?.echo();
			if (reviewChanged(error))
				report(attempt ? "The review changed. This attempt was rejected. Earlier delivery is still unconfirmed." :
					"The review changed. Your unsent draft is saved on this phone.");
			else if (recovery && recovery === savedGuidance && error instanceof HostError && error.body?.code === "CHAT_STEER_UNCERTAIN")
				report("Earlier guidance is still unconfirmed. You can send a separate reply.");
			else if (controller.signal.aborted && !dispatched)
				report(controller.signal.reason instanceof StaleWrite ? failure(controller.signal.reason) : "");
			else report(failure(error, currentFiles(), dispatched || !!recovery));
		} finally {
			guard.dispose();
			if (!client.signal.aborted) client.invalidate();
			active.current = null;
			lock(false);
		}
	}
	const recipient = controls?.recipient ?? scope.owner;
	const target = controls?.target ?? recipient;
	const count = [quote && "Quote", files.length ? files.length + (files.length === 1 ? " file" : " files") : ""].filter(Boolean).join(" · ");
	const validation = oversized ? chatLengthError : state === "expired" ? failure(new Error("STALE")) : picker.error;
	const delivery = attempt && !sending ? "Previous attempt unconfirmed. Check the host before sending." : "";
	const progress = !requesting && !progressing && uncertain ? "Compaction unconfirmed. Check the conversation before trying again." : "";
	const notice = controls?.interruptStatus || error || (!progressing && !requesting && reason) || delivery;
	const status = [notice, validation !== notice && validation].filter(Boolean).join(" ") || controls?.feedback;
	const guidanceReceipt = guidance && !sending &&
		<button disabled={receiptBlocked} onClick={() => send(true)}>Check guidance receipt</button>;
	const extras = <>
		{quote && <div className="row quoted"><blockquote>{quote.text}</blockquote>
			<button className="ghost" disabled={sending} aria-label="Remove quote" onClick={controls?.removeQuote}><XIcon /></button></div>}
		<AttachmentRows files={files} preview={file => {
			if (local(file)) open({ ...address, file: file.id, name: file.name, bytes: file.bytes, mimeType: file.mimeType });
		}} disabled={sending || pending} checking={state === "checking"} expired={state === "expired"} remove={opening?.locked ? undefined : file => {
			replaceSelection(files.filter(f => f !== file));
			dispose(address, [file]);
			report("");
		}} />
	</>;
	const discard = <button className="secondary" disabled={sending || pending} onClick={() => confirmDiscard(true)}>Discard phone copy</button>;
	const cancel = pending ? "Cancel file preparation" : delivering ? "Cancel submission" : undefined;
	const action = cancel ?? label;
	const composer = <section className={"reply" + (expanded ? " writing" : "")} aria-label="Reply"
		{...controls && commands.events} onChange={() => {
			revision.current++;
			commands.edited();
			if (error && !attempt) report("");
		}}>
		<div className="reply-context">
			{status && <p role={error || validation ? "alert" : "status"}>{status}</p>}
			{progress && <p role="status">{progress}</p>}
			{count && <button className="ghost included" aria-label={count + " · " + (files[0]?.name ?? quote?.text)} onClick={() => review(true)}>
				<strong>{count}</strong><span>{files[0]?.name ?? quote?.text}</span><ChevronIcon direction="right" />
			</button>}
			{attempt?.steer && !sending && <>
				{guidanceReceipt}
				<button className="secondary" disabled={pending} onClick={() => {
					// Save the receipt before freeing the ordinary request slot.
					saveGuidance(attempt);
					save(undefined);
					report("");
					controls?.editor.current?.focus();
				}}>Start separate reply</button>
			</>}
			{pending && <p className="preparing" role="status"><BusyIcon />Preparing files…</p>}
		</div>
		{commands.picker}
		<div className="reply-line">
			<button className="ghost" aria-label={picker.error ? "Retry selection" : scope.kind === "review" ? "Attach images" : "Attach files"}
				aria-description={imagesUnavailable ? "This reviewer does not accept images." : undefined}
				disabled={imagesUnavailable || requesting || sending || opening?.locked || pending || state !== "ready" || files.length >= 8} onClick={picker.pick}><PlusIcon /></button>
			<DraftField scope={view} editor={opening?.editor ?? controls?.editor} submit={() => send()} label={opening ? "First message" : "Message " + target}
				placeholder={opening ? "Message" : "Message " + recipient} expanded={expanded} />
			<button key={cancel ?? "submit"} className={cancel ? "reply-cancel" : "chat-arrow"}
				aria-label={cancel ?? (error && !attempt?.steer ? "Retry · " : "") + label}
				aria-busy={cancel ? undefined : requesting || sending} aria-description={status || progress || undefined}
				disabled={!cancel && (blocked || !!reason || attempt?.steer)}
				onPointerDown={event => {
					pressedAction.current = action;
					if (cancel || command || commands.picker) event.preventDefault();
				}}
				onPointerCancel={() => { pressedAction.current = undefined; }}
				onClick={event => {
					// Chromium can retarget a touch click when a pick finishes under
					// the finger. Keyboard and assistive clicks have no pointer press.
					const pressed = pressedAction.current;
					pressedAction.current = undefined;
					if (event.detail && pressed !== action) return;
					if (pending) picker.cancel();
					else if (delivering) active.current?.abort();
					else void send();
				}}>{cancel ? <XIcon /> : <ChatArrow />}</button>
		</div>
	</section>;
	return <>
		{readOnly ? <button className="ghost" onClick={() => review(true)}>
			{attempt || savedGuidance ? "Unconfirmed delivery" : "Unsent draft"} · View phone copy
		</button> : <>
			<HeaderOptions more section="reply">
				{controls?.interrupt}
				<button className="ghost" onClick={() => {
					resume.current = !!menu.reply && menu.reply === (controls?.editor ?? opening?.editor)?.current;
					expand(true);
				}}><Maximize2 />Expand reply</button>
				{savedGuidance && guidanceReceipt}
			</HeaderOptions>
			{expanded ? <Sheet title="Write reply" subtitle={target} close={() => expand(false)}
				progress={connectionProgress(phase, opening?.progress)}>{composer}</Sheet> : composer}
		</>}
		{reviewing && (readOnly || count) && <Sheet title={readOnly ? "Phone copy" : "Included in reply"} close={() => review(false)}>
			{readOnly && <>
				<p>Chat is closed. Select unsent text to copy it or remove files below.</p>
				{status && <p role="status">{status}</p>}
				{progress && <p role="status">{progress}</p>}
				{prompt && <label>Select to copy<textarea readOnly value={prompt} /></label>}
			</>}
			{extras}
			{readOnly && <>{guidanceReceipt}{!attempt?.steer && (prompt || count) && discard}</>}
		</Sheet>}
		{viewer}
		{discarding && <Confirmation title="Discard phone copy?" confirmLabel="Discard" cancel={() => confirmDiscard(false)}
			confirm={() => { clearDraft(); save(undefined); confirmDiscard(false); review(false); }}>
			Your unsaved edits and file selections will be lost.
		</Confirmation>}
	</>;
}
