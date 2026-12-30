import type { components } from "../../frontend/src/api/schema";
import { isStagedAttachmentPath, withAttachmentReferences } from "../../frontend/src/renderer/components/chat/messageAttachments";
import type { Reviewer } from "./reviewers";
import type { NativePort } from "./bridge";
import { HostError, type WriteGuard, type Session, type FileScope, type PairedClient, type Conversation } from "./client";
import { acceptsMessages, chatWrite, ChatChanged, checkDestination, reviewWriteTarget, checkQuote, recorded, type DraftQuote } from "./conversation";

declare global {
	interface Window { aoDocuments?: NativePort }
}

export type Saved = components["schemas"]["WorkQueueAttachment"];
export type Selected = Omit<Saved, "path"> & { id: string; staged?: string; bound?: string };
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

export function checkLimits(files: FileEntry[], images = false) {
	if (images && (files.some(f => !/^image\/(png|jpeg|webp|gif)$/.test(f.mimeType) || f.bytes > 10 * 1048576) ||
		files.reduce((sum, f) => sum + f.bytes, 0) > 25 * 1048576)) throw new Error("IMAGES");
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
	checkLimits(files, address.scope.kind === "review");
	await Promise.all(files.filter(local).map(async file => {
		const [actual] = await documents(address, "check", file.id);
		if (actual.name !== file.name || actual.bytes !== file.bytes || actual.mimeType !== file.mimeType) throw new Error("STALE");
	}));
}

export interface Submission extends Address {
	chat?: Conversation; lead?: Session; reviewer?: Reviewer; quote?: DraftQuote; beforeDelivery?: (paths: string[]) => Promise<void>; dispatched?: () => void;
	files: FileEntry[]; prompt: string; requestId: string; retryPaths?: string[];
}

function validPaths(paths: string[], count: number) {
	return Array.isArray(paths) && paths.length === count && new Set(paths).size === count &&
		paths.every(p => typeof p === "string" && isStagedAttachmentPath(p));
}

// No operation starts from render or reconnect. Callers lock the reviewed
// selection during submission. Recheck the owner and revision at the host.
export async function submitFiles(api: PairedClient, input: Submission, staged: (entries: FileEntry[]) => void, signal: AbortSignal, checked: WriteGuard):
	Promise<{ notice: string; queued?: boolean; turnId?: string }> {
	const { files, scope, handle, prompt, requestId, retryPaths } = input;
	const { owner: sessionId } = scope;
	const stale = new HostError("files", 409);
	if (!api.writable || checked.signal !== api.signal || handle !== api.scope.handle) throw stale;
	if (tooLong(prompt, scope.kind === "chat", files)) throw new Error("LENGTH");
	const selected = files.filter(local);
	if (selected.length !== files.length) throw stale;
	if (scope.kind === "review") {
		const { reviewer, chat, lead } = input;
		if (!reviewer || !chat || !lead || input.quote || retryPaths || selected.some(f => f.staged)) throw stale;
		await input.beforeDelivery?.([]);
		return chatWrite(api, scope, lead, signal, checked, "sendReviewerConversationMessage", async guard => {
			await validateSelection({ handle, scope }, selected);
			const current = await checkDestination(api, { ...scope, reviewer }, signal, chat, lead);
			if (recorded(current, requestId)) return { notice: "Message recorded" };
			if (files.length && !current.capabilities?.includes("images")) throw new ChatChanged("access");
			const { body } = await api.write("sendReviewerConversationMessage", {
				...reviewWriteTarget(reviewer, current), text: prompt, clientMessageId: requestId,
				images: selected.length ? { scope, ids: selected.map(f => f.id) } : undefined,
			}, guard, signal, input.dispatched);
			return receipt(body);
		});
	}
	if (scope.kind !== "chat" || input.reviewer) throw stale;
	if (retryPaths !== undefined && !validPaths(retryPaths, selected.length)) throw stale;
	if (selected.some(file => file.staged && !isStagedAttachmentPath(file.staged))) throw new Error("STALE");
	let expected = input.chat;
	const quote = input.quote;
	const sequence = quote && (quote.sequence ?? expected?.messages.find(m => m.id === quote.messageId)?.sequence);
	async function verify() {
		await validateSelection({ handle, scope }, selected);
		const current = await checkDestination(api, scope, signal, expected, input.lead);
		expected ??= current;
		if (recorded(current, requestId)) return false;
		if (!acceptsMessages(current)) throw new ChatChanged("closed");
		if (quote) await checkQuote(api, current, signal, { ...quote, sequence });
		return true;
	}
	const confirmed = { notice: "Message recorded" };
	// A binding covers the prompt and the entire ordered footer. Even when
	// adding to a legacy selection, never bind just the new suffix.
	const bound = selected.some(f => f.bound);
	if (!retryPaths && selected.some(f => !f.staged || bound && f.bound !== requestId)) {
		const result = await chatWrite(api, scope, input.lead, signal, checked, "stageSessionAttachments", async guard => {
			if (!await verify()) return;
			return api.write("stageSessionAttachments", { scope, retained: [], ids: selected.map(f => f.id), body: { clientMessageId: requestId, prompt } }, guard, signal);
		});
		if (!result) return confirmed;
		const { body } = result;
		if (body.sessionId !== sessionId || !validPaths(body.paths, selected.length) ||
			(body.bound !== undefined && typeof body.bound !== "boolean") || (bound && !body.bound))
			throw new HostError("stageSessionAttachments", 409);
		let index = 0;
		for (const file of selected) {
			file.staged = body.paths[index++];
			if (body.bound) file.bound = requestId;
		}
		staged(selected);
	}
	const paths = retryPaths ?? selected.map(f => f.staged!);
	const text = withAttachmentReferences(prompt, paths);
	if (overLimit(text)) throw new Error("LENGTH");
	if (signal.aborted) throw new DOMException("Cancelled", "AbortError");
	await input.beforeDelivery?.(paths);
	return chatWrite(api, scope, input.lead, signal, checked, "sendSessionConversationMessage", async guard => {
		if (!await verify()) return confirmed;
		const { body } = await api.write("sendSessionConversationMessage", {
			sessionId, text, clientMessageId: requestId,
			excerpts: quote ? [{ messageId: quote.messageId, conversationId: quote.conversationId, revision: quote.revision, text: quote.text }] : undefined,
		}, guard, signal, input.dispatched);
		return receipt(body);
	});
}

function receipt(body: components["schemas"]["SendConversationMessageResponse"]) {
	if (typeof body.duplicate !== "boolean") throw new Error("UNCERTAIN");
	return { turnId: body.turnId, queued: body.state === "queued", notice: body.state === "queued" ? "Queued for the next turn" : body.duplicate ? "Message recorded" : "Message accepted" };
}
