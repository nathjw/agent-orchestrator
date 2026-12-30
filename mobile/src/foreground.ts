import { HostError, idleRefreshMs, PairedClient, type Projects, type Scope } from "./client";
import type { NativePort } from "./bridge";

export interface SnapshotData extends Projects, Scope { synced: number }

// Open at the head *before* taking a snapshot. A retained cursor can disappear
// after restart or pruning. No replay or unbounded walk through old changes.
export function foreground(port: NativePort, scope: Scope, update: (data: SnapshotData) => void,
	lost: (error: HostError) => void) {
	let cursor: bigint | undefined;
	let reading: Promise<void> | undefined;
	let queued = false;
	let timer: ReturnType<typeof setTimeout> | undefined;
	let idle: ReturnType<typeof setInterval> | undefined;
	const client = new PairedClient(port, scope, stop, start);
	function start() {
		clearTimeout(timer);
		return reading ??= refresh();
	}
	function stop(error: unknown) {
		if (client.signal.aborted) return;
		client.close();
		lost(error instanceof HostError ? error : new HostError("events"));
	}
	client.signal.addEventListener("abort", () => { clearTimeout(timer); clearInterval(idle); });

	async function refresh() {
		timer = undefined;
		queued = false;
		const epoch = client.continuity;
		try {
			const { body } = await client.read("listProjects", {});
			if (client.signal.aborted) return;
			if (!Array.isArray(body.projects) || body.projects.some(p => !p || typeof p.name !== "string" || typeof p.id !== "string")) {
				throw new HostError("listProjects", 0, undefined, undefined, "INCOMPATIBLE");
			}
			// Ordered changes queue a follow-up without starving this snapshot.
			if (!client.reconciled(epoch, body.projects)) return;
			update({ projects: body.projects, ...scope, synced: Date.now() });
		} catch (error) { stop(error); }
		finally {
			reading = undefined;
			if (queued && !client.signal.aborted) schedule();
		}
	}
	function schedule() {
		if (reading) queued = true;
		else timer ??= setTimeout(start, 500);
	}
	client.subscribe(schedule);
	void client.stream(frame => {
		if (frame.type === "heartbeat" || !("seq" in frame)) return;
		const seq = BigInt(frame.seq);
		if (frame.type === "cursor") {
			if (cursor !== undefined) throw new Error("Unexpected cursor");
			cursor = seq;
			client.invalidate();
			// Project metadata changes need not have a CDC event.
			idle = setInterval(() => client.invalidate("periodic"), idleRefreshMs);
			return;
		}
		if (cursor === undefined || !("projectId" in frame)) throw new Error("Missing cursor");
		if (seq <= cursor) return;
		const gap = seq !== cursor + 1n;
		cursor = seq;
		if (gap) client.loseContinuity();
		else client.invalidate(frame);
	}).catch(stop);
	return client;
}
