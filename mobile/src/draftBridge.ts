import type { NativePort } from "./bridge";
import { workspaceLimit } from "./hosts";

declare global {
	interface Window { aoDrafts?: NativePort }
}

export interface DraftSession {
	workspace: string;
	entries: Record<string, string>;
	write(changes: Record<string, string>, migration: string): Promise<void>;
}

let sequence = 0;
const pending = new Map<string, (response?: Reply) => void>();
interface Reply { v: number; id: string; handle: string; session: string; workspace: string; entries: Record<string, string> }

// The local channel can acknowledge writes during a reconnect. Correlate every
// reply, including late replies to a previous pairing or an abandoned open.
function call(handle: string, payload: { op: "open" } | {
	op: "patch"; session: string; changes: Record<string, string>; migration: string;
}): Promise<Reply> {
	return new Promise((resolve, reject) => {
		const port = window.aoDrafts;
		const id = String(++sequence);
		const raw = JSON.stringify({ v: 1, id, handle, ...payload });
		if (!port || raw.length > 2 * 1024 * 1024 || pending.size >= 64) return reject();
		const timeout = setTimeout(() => finish(), 15000);
		function finish(reply?: Reply) {
			clearTimeout(timeout);
			pending.delete(id);
			if (reply?.v === 1 && reply.handle === handle && typeof reply.session === "string" &&
				reply.session && (payload.op === "open" || payload.session === reply.session)) resolve(reply);
			else reject();
		}
		pending.set(id, finish);
		port.onmessage = ({ data }) => {
			try {
				if (typeof data !== "string" || data.length > 10 * 1024 * 1024) throw new Error();
				const reply = JSON.parse(data);
				if (typeof reply.id !== "string") throw new Error();
				pending.get(reply.id)?.(reply);
			} catch {
				for (const fail of pending.values()) fail();
			}
		};
		try { port.postMessage(raw); } catch { finish(); }
	});
}

export async function openDrafts(handle: string): Promise<DraftSession> {
	const { session, workspace, entries } = await call(handle, { op: "open" });
	if (typeof workspace !== "string" || workspace.length > workspaceLimit || !entries || Array.isArray(entries) ||
		typeof entries !== "object" || Object.values(entries).some(value => typeof value !== "string")) throw new Error();
	return { workspace, entries, async write(changes, migration) {
		await call(handle, { op: "patch", session, changes, migration });
	} };
}

export function connectDrafts(handle: string, ready: (session: DraftSession) => void, fail: () => void, _initial?: string) {
	let active = true;
	void openDrafts(handle).then(session => { if (active) ready(session); }).catch(() => { if (active) fail(); });
	return () => { active = false; };
}
