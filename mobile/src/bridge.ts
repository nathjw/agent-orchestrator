import { parseResult, workspaceLimit, type Result } from "./hosts";

export interface NativePort {
	postMessage(data: string): void;
	onmessage: ((event: MessageEvent<string>) => void) | null;
}

declare global {
	interface Window { aoBootstrap?: NativePort; aoBack?: () => boolean }
}

export interface Fields { label: string; address: string; trusted: boolean }
export type Command =
	| { op: "hosts" }
	| { op: "commitCheckpoint"; handle: string; workspace: string }
	| ({ op: "pair" } & Fields)
	| ({ op: "save"; handle: string } & Fields)
	| { op: "select" | "reconnect" | "forget"; handle: string };

let sequence = 0;

export function checkpoint(port: NativePort, handle: string, workspace: string) {
	if (workspace.length > workspaceLimit) throw new Error("Workspace full");
	port.postMessage(JSON.stringify({ v: 1, id: String(++sequence), op: "checkpoint", handle, workspace }));
}

export function saveEditor(port: NativePort, handle: string, view: string) {
	port.postMessage(JSON.stringify({ v: 1, id: String(++sequence), op: "editor", handle, view }));
}

export function remember(port: NativePort, view: string) {
	port.postMessage(JSON.stringify({ v: 1, id: String(++sequence), op: "remember", view }));
}

// One receiver per frame. Abort both the native call and the stale reply.
export function request(port: NativePort | undefined, command: Command | "bootstrap" | "ready", signal: AbortSignal): Promise<Result> {
	return new Promise((resolve, reject) => {
		if (!port || port.onmessage || signal.aborted) return reject(new Error("Bridge unavailable"));
		const id = String(++sequence);
		const payload = typeof command === "string" ? { op: command } : command;
		if (typeof command !== "string" && command.op === "commitCheckpoint" && command.workspace.length > workspaceLimit)
			return reject(new Error("Workspace full"));
		function finish(result?: Result) {
			clearTimeout(timeout);
			signal.removeEventListener("abort", cancel);
			port!.onmessage = null;
			if (result) resolve(result);
			else reject(new Error("Startup failed"));
		}
		function cancel() {
			finish();
			try { port!.postMessage(JSON.stringify({ v: 1, id, op: "cancel" })); } catch { /* detached */ }
		}
		// Pair waits for the native dialog. Each network call has its own deadline.
		const timeout = payload.op === "pair" ? undefined : setTimeout(cancel, typeof command === "string" || payload.op === "commitCheckpoint" ? 5000 : 35000);
		signal.addEventListener("abort", cancel);
		port.onmessage = ({ data }) => {
			if (typeof data !== "string" || data.length > 400000) return finish();
			try {
				const reply = JSON.parse(data);
				// A malformed envelope may have no usable ID. Release the sole
				// pending request even when pairing is waiting for native input.
				if (reply.v === 1 && reply.id === undefined && reply.error === "invalid") return finish();
				if (reply.id !== id) return;
				if (reply.v !== 1) return finish();
				if (typeof command === "string") {
					return finish(reply.result === (command === "bootstrap" ? "started" : "ready") ? { error: "" } : undefined);
				}
				if (payload.op === "commitCheckpoint") return finish(reply.result?.error === "" ? { error: "" } : undefined);
				const result = parseResult(reply.result);
				if (typeof reply.generation === "string" && /^[a-f0-9-]{36}$/.test(reply.generation)) result.generation = reply.generation;
				if (payload.op === "hosts" && reply.coldLaunch === true) result.coldLaunch = true;
				if (payload.op === "hosts" && typeof reply.view === "string") result.view = reply.view;
				finish(result);
			} catch {
				finish();
			}
		};
		try {
			port.postMessage(JSON.stringify({ v: 1, id, ...payload }));
		} catch {
			finish();
		}
	});
}
