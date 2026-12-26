import type { components } from "../../frontend/src/api/schema";
import { isStagedAttachmentPath, withAttachmentReferences } from "../../frontend/src/renderer/components/chat/messageAttachments";
import type { NativePort } from "./bridge";
import { HostError, type FileScope, type PairedClient, type Conversation, type Excerpt } from "./client";
import { acceptsMessages, activeTurn, checkDestination, checkQuote, recorded } from "./conversation";

declare global {
	interface Window { aoDocuments?: NativePort }
}

export type Saved = components["schemas"]["WorkQueueAttachment"];
export type Selected = Omit<Saved, "path"> & { id: string; staged?: string };
export type FileEntry = Selected | Saved;
export type QueueItem = components["schemas"]["WorkQueueItem"];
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
	chat?: Conversation; quote?: Excerpt; steer?: boolean; beforeDelivery?: () => void;
	files: FileEntry[]; prompt: string; title: string; laneId: string; taskType: "planning" | "implementation";
	edit: boolean; requestId: string; retry: boolean;
}

// No operation starts from render or reconnect. Callers lock the reviewed
// selection during submission. Recheck the owner and revision at the host.
export async function submitFiles(api: PairedClient, input: Submission, staged: (entries: FileEntry[]) => void, signal: AbortSignal):
	Promise<{ notice: string; revision?: number; activityId?: string; turnId?: string }> {
	const { files, scope, handle, prompt, requestId, taskType, title, laneId, edit } = input;
	const { project: projectId, owner: sessionId } = scope;
	const checked = api.version;
	const stale = new HostError("files", 409);
	if (!api.writable || handle !== api.scope.handle) throw stale;
	if (tooLong(prompt, scope.kind === "chat", files)) throw new Error("LENGTH");
	await validateSelection({ handle, scope }, files);
	const selected = files.filter(local);
	const ids = selected.map(file => file.id);
	const retained = files.flatMap(f => "path" in f ? [{ path: f.path, bytes: f.bytes }] : []);
	if (retained.length && (!edit || scope.kind !== "queue")) throw stale;
	if (scope.kind === "chat") {
		const current = await checkDestination(api, scope, signal, input.chat);
		if (recorded(current, requestId)) return { notice: "Message recorded" };
		if (!acceptsMessages(current)) throw stale;
		checkQuote(current, input.quote);
		if (input.steer) {
			if (input.quote || !input.chat || !current.capabilities?.includes("steer") ||
				!activeTurn(current) || activeTurn(input.chat)?.id !== activeTurn(current)?.id) throw stale;
		}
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
			const latest = await checkDestination(api, scope, signal, input.chat);
			checkQuote(latest, input.quote);
			if (!acceptsMessages(latest) || input.steer && (!latest.capabilities?.includes("steer") ||
				activeTurn(latest)?.id !== activeTurn(current)?.id)) throw stale;
		}
		const args = { sessionId, text, clientMessageId: requestId };
		if (signal.aborted) throw new DOMException("Cancelled", "AbortError");
		input.beforeDelivery?.();
		if (input.steer) {
			const { body } = await api.write("steerSessionConversationTurn", args, checked, signal);
			if (!body.providerTurnId) throw new Error("UNCERTAIN");
			return { notice: "Guidance accepted", activityId: body.activityId };
		}
		const { body } = await api.write("sendSessionConversationMessage",
			{ ...args, excerpts: input.quote ? [input.quote] : undefined }, checked, signal);
		if (typeof body.duplicate !== "boolean") throw new Error("UNCERTAIN");
		return { turnId: body.turnId, notice: body.state === "queued" ? "Queued for the next turn" : body.duplicate ? "Message recorded" : "Message accepted" };
	}
	if (scope.kind === "launch") {
		const { body } = await api.read("listProjects", {}, signal);
		if (!body.projects.some(p => p.id === projectId && !p.archivedAt && !p.folderMissing)) throw stale;
		const result = await api.write("spawnSession", { scope, ids, retained,
			body: { prompt, taskType, clientRequestId: requestId } }, checked, signal);
		if (result.body.session.projectId !== projectId || !result.body.session.id) throw stale;
		return { notice: "Task created · " + result.body.session.id };
	}
	const itemId = edit ? scope.owner : "wq-" + requestId;
	if (input.retry || edit) {
		try {
			const { body: { item } } = await api.read("getWorkQueueItem", { projectId, itemId }, signal);
			if (item.id !== itemId || item.projectId !== projectId) throw stale;
			if (!edit) return { notice: "Draft already recorded · " + item.id };
			if (JSON.stringify([item.id, item.createdAt]) !== scope.instance ||
				String(item.revision) !== scope.version || !item.draft || item.state !== "pending" ||
				retained.some(ref => !item.attachments?.some(f => f.path === ref.path && f.bytes === ref.bytes))) throw stale;
		} catch (error) {
			if (edit || !(error instanceof HostError) || error.status !== 404 || error.body?.code !== "WORK_ITEM_NOT_FOUND") throw error;
		}
	}
	const { body } = await api.read("getProjectWorkQueue", { projectId }, signal);
	if (!body.lanes.some(l => l.projectId === projectId && l.id === laneId)) throw stale;
	const brief = { title, prompt, laneId };
	const result = edit ? await api.write("editFileDraft", { scope, ids, retained,
		body: { ...brief, revision: Number(scope.version) } }, checked, signal) :
		await api.write("createFileDraft", { scope, ids, retained, body: { ...brief, clientRequestId: requestId } }, checked, signal);
	if (result.body.item.id !== itemId || result.body.item.projectId !== projectId || !result.body.item.draft) throw stale;
	const { revision } = result.body.item;
	if (edit && (!Number.isSafeInteger(revision) || revision <= Number(scope.version))) throw stale;
	return { notice: "Draft saved · " + itemId, revision: edit ? revision : undefined };
}
