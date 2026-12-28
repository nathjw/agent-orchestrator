import type { components } from "../../frontend/src/api/schema";
import { isStagedAttachmentPath, withAttachmentReferences } from "../../frontend/src/renderer/components/chat/messageAttachments";
import type { NativePort } from "./bridge";
import { HostError, StaleWrite, type WriteGuard, type Session, type FileScope, type PairedClient, type Conversation, type Excerpt } from "./client";
import { acceptsMessages, checkDestination, checkQuote, recorded } from "./conversation";

declare global {
	interface Window { aoDocuments?: NativePort }
}

export type Saved = components["schemas"]["WorkQueueAttachment"];
export type Selected = Omit<Saved, "path"> & { id: string; staged?: string };
export type FileEntry = Selected | Saved;
export type Address = { handle: string; scope: FileScope };
export const local = (file: FileEntry): file is Selected => "id" in file;

// The host chooses the extension. Reserve the attachment store's maximum
// basename until staging returns the exact path, including on retries.
const reservedPath = ".ao/attachments/" + "x".repeat(255);
const overLimit = (text: string) => new TextEncoder().encode(text).length > 102400;
export function tooLong(prompt: string, chat: boolean, files: FileEntry[]) {
	return overLimit(chat ? withAttachmentReferences(prompt, files.filter(local).map(f => f.staged ?? reservedPath)) : prompt);
}

export function checkLimits(files: FileEntry[]) {
	if (files.length > 8 || files.some(f => !Number.isSafeInteger(f.bytes) || f.bytes < 1 || f.bytes > 50 * 1048576) ||
		files.reduce((sum, file) => sum + file.bytes, 0) > 100 * 1048576) throw new Error("LIMIT");
}

let sequence = 0;
const pending = new Map<string, (value: unknown) => void>();
// DocumentsUI temporarily backgrounds the network client. Only the native
// picker can return descriptors, still bound to the original pairing.
export function documents(address: Address, op: "pick" | "remove" | "check", file?: string, signal?: AbortSignal) {
	return new Promise<Selected[]>((resolve, reject) => {
		const port = window.aoDocuments;
		if (!port || signal?.aborted) return reject(new Error("STALE"));
		const id = String(++sequence);
		const msg = { v: 1, id, ...address, file, op };
		const send = (action: string) => port.postMessage(JSON.stringify({ ...msg, op: action }));
		if (op === "remove") { send(op); resolve([]); return; }
		port.onmessage = ({ data }) => {
			if (typeof data !== "string" || data.length > 16384) return;
			try {
				const reply = JSON.parse(data);
				if (reply.v === 1) pending.get(reply.handle + "/" + reply.id)?.(reply.result);
			} catch { /* A malformed result cannot grant access. */ }
		};
		const key = address.handle + "/" + id;
		const timer = setTimeout(cancel, op === "pick" ? 300000 : 5000);
		function finish() {
			clearTimeout(timer);
			pending.delete(key);
			signal?.removeEventListener("abort", cancel);
		}
		function cancel() {
			finish();
			reject(new Error("CANCELLED"));
			try { send("cancel"); } catch { /* detached */ }
		}
		signal?.addEventListener("abort", cancel);
		pending.set(key, result => {
			finish();
			if (typeof result === "string") return reject(new Error(result));
			const entries = op === "pick" ? result : [result];
			if (!Array.isArray(entries) || !entries.length || entries.some(f => !f || typeof f.name !== "string" ||
				typeof f.id !== "string" || typeof f.mimeType !== "string" || "path" in f || "data" in f ||
				(op === "check" && f.id !== file))) return reject(new Error("STALE"));
			resolve(entries.map(({ id, name, bytes, mimeType }) => ({ id, name, bytes, mimeType })));
		});
		try { send(op); } catch { cancel(); }
	});
}

export async function validateSelection(address: Address, files: FileEntry[]) {
	checkLimits(files);
	await Promise.all(files.filter(local).map(async file => {
		const [actual] = await documents(address, "check", file.id);
		if (actual.name !== file.name || actual.bytes !== file.bytes || actual.mimeType !== file.mimeType) throw new Error("STALE");
	}));
}

export interface Submission extends Address {
	chat?: Conversation; lead?: Session; quote?: Excerpt; beforeDelivery?: () => Promise<void>;
	files: FileEntry[]; prompt: string; requestId: string;
}

// No operation starts from render or reconnect. Callers lock the reviewed
// selection during submission. Recheck the owner and revision at the host.
export async function submitFiles(api: PairedClient, input: Submission, staged: (entries: FileEntry[]) => void, signal: AbortSignal, checked: WriteGuard):
	Promise<{ notice: string; queued?: boolean; turnId?: string }> {
	const { files, scope, handle, prompt, requestId } = input;
	const { owner: sessionId } = scope;
	const stale = new HostError("files", 409);
	if (!api.writable || checked.signal !== api.signal || handle !== api.scope.handle) throw stale;
	if (tooLong(prompt, scope.kind === "chat", files)) throw new Error("LENGTH");
	await validateSelection({ handle, scope }, files);
	const selected = files.filter(local);
	const retained = files.flatMap(f => "path" in f ? [{ path: f.path, bytes: f.bytes }] : []);
	if (retained.length) throw stale;
	if (scope.kind === "chat") {
		const current = await checkDestination(api, scope, signal, input.chat, input.lead);
		if (recorded(current, requestId)) return { notice: "Message recorded" };
		if (!acceptsMessages(current)) throw stale;
		checkQuote(current, input.quote);
		const fresh = selected.filter(f => !f.staged);
		if (fresh.length) {
			const { body } = await api.write("stageSessionAttachments",
				{ scope, retained, ids: fresh.map(f => f.id), body: {} }, checked, signal);
			if (body.sessionId !== sessionId || body.paths.length !== fresh.length ||
				!body.paths.every(p => typeof p === "string" && isStagedAttachmentPath(p)) || new Set(body.paths).size !== body.paths.length) throw stale;
			let index = 0;
			for (const file of fresh) file.staged = body.paths[index++];
			staged(selected);
		}
		const text = withAttachmentReferences(prompt, selected.map(f => f.staged!));
		if (overLimit(text)) throw new Error("LENGTH");
		// Staging can take minutes. Recheck the target after the transfer.
		if (fresh.length && input.chat) {
			const latest = await checkDestination(api, scope, signal, input.chat, input.lead);
			checkQuote(latest, input.quote);
			if (!acceptsMessages(latest)) throw stale;
		}
		const args = { sessionId, text, clientMessageId: requestId };
		if (signal.aborted) throw new DOMException("Cancelled", "AbortError");
		await input.beforeDelivery?.();
		if (signal.aborted) throw new DOMException("Cancelled", "AbortError");
		const send = (guard: WriteGuard) => api.write("sendSessionConversationMessage",
			{ ...args, excerpts: input.quote ? [input.quote] : undefined }, guard, signal);
		// A matching event during validation or checkpointing may just be
		// streaming text. Recheck the original destination at most once.
		async function deliver() {
			try { return await send(checked); }
			catch (error) {
				if (!(error instanceof StaleWrite) || !api.writable || api.continuity !== checked.continuity) throw error;
			}
			const guard = api.guard(scope.project, [sessionId, input.lead?.id ?? sessionId]);
			try {
				const latest = await checkDestination(api, scope, signal, input.chat ?? current, input.lead);
				checkQuote(latest, input.quote);
				if (!acceptsMessages(latest)) throw stale;
				return await send(guard);
			} finally { guard.dispose(); }
		}
		const { body } = await deliver();
		if (typeof body.duplicate !== "boolean") throw new Error("UNCERTAIN");
		return { turnId: body.turnId, queued: body.state === "queued", notice: body.state === "queued" ? "Queued for the next turn" : body.duplicate ? "Message recorded" : "Message accepted" };
	}
	// Work items and direct launches require their own review and receipt paths.
	throw stale;
}
