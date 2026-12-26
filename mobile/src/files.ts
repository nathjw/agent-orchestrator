import type { components } from "../../frontend/src/api/schema";
import { isStagedAttachmentPath, withAttachmentReferences } from "../../frontend/src/renderer/components/chat/messageAttachments";
import type { NativePort } from "./bridge";
import { HostError, type FileScope, type PairedClient } from "./client";
import { instance, presentation } from "./discovery";

declare global {
	interface Window { aoDocuments?: NativePort }
}

export type Saved = components["schemas"]["WorkQueueAttachment"];
export type Selected = Omit<Saved, "path"> & { id: string; staged?: string };
export type FileEntry = Selected | Saved;
export type QueueItem = components["schemas"]["WorkQueueItem"];
export type Address = { handle: string; scope: FileScope };
export const local = (file: FileEntry): file is Selected => "id" in file;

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
	files: FileEntry[]; prompt: string; title: string; laneId: string; taskType: "planning" | "implementation";
	edit: boolean; requestId: string; retry: boolean;
}

// No operation starts from render or reconnect. Callers lock the reviewed
// selection during submission. Recheck the owner and revision at the host.
export async function submitFiles(api: PairedClient, input: Submission, staged: (entries: FileEntry[]) => void, signal: AbortSignal) {
	const { files, scope, handle, prompt, requestId, taskType, title, laneId, edit } = input;
	const { project: projectId, owner: sessionId } = scope;
	const checked = api.version;
	const stale = new HostError("files", 409);
	if (!api.writable || handle !== api.scope.handle) throw stale;
	await validateSelection({ handle, scope }, files);
	const selected = files.filter(local);
	const ids = selected.map(file => file.id);
	const retained = files.flatMap(f => "path" in f ? [{ path: f.path, bytes: f.bytes }] : []);
	if (retained.length && (!edit || scope.kind !== "queue")) throw stale;
	if (scope.kind === "chat") {
		const { body: { session } } = await api.read("getSession", { sessionId }, signal);
		if (instance(session) !== scope.instance || (session.projectId ?? "") !== projectId ||
			session.mode !== "chat" || presentation(session).closed || session.taskAgentLocked || session.taskAgentStopPending ||
			session.taskCostLimitReached || session.statusReadiness !== "ready") throw stale;
		const { body: conversation } = await api.read("getSessionConversation", { sessionId }, signal);
		if (conversation.sessionId !== sessionId) throw stale;
		if (conversation.messages.some(m => m.clientMessageId === requestId)) return "Message recorded";
		if (conversation.controller !== "ready" && conversation.controller !== "busy") throw stale;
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
		const { body } = await api.write("sendSessionConversationMessage", { sessionId, text, clientMessageId: requestId }, checked, signal);
		if (typeof body.duplicate !== "boolean") throw stale;
		return "Message recorded";
	}
	if (scope.kind === "launch") {
		const { body } = await api.read("listProjects", {}, signal);
		if (!body.projects.some(p => p.id === projectId && !p.archivedAt && !p.folderMissing)) throw stale;
		const result = await api.write("spawnSession", { scope, ids, retained,
			body: { prompt, taskType, clientRequestId: requestId } }, checked, signal);
		if (result.body.session.projectId !== projectId || !result.body.session.id) throw stale;
		return "Task created · " + result.body.session.id;
	}
	const itemId = edit ? scope.owner : "wq-" + requestId;
	if (input.retry || edit) {
		try {
			const { body: { item } } = await api.read("getWorkQueueItem", { projectId, itemId }, signal);
			if (item.id !== itemId || item.projectId !== projectId) throw stale;
			if (!edit) return "Draft already recorded · " + item.id;
			if (String(item.revision) !== scope.version || !item.draft || item.state !== "pending" ||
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
	return "Draft saved · " + itemId;
}
