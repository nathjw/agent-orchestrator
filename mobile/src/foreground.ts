import { HostError, PairedClient, type Projects, type Scope } from "./client";
import type { NativePort } from "./bridge";

export interface SnapshotData extends Projects, Scope { synced: number }

const idleRefreshMs = 90000;

// Both the project catalogue and a live query can outlast a quiet tick.
// Keep one follow-up per reader. Real changes take priority over polling,
// including during the interval after a slow read settles.
export function refreshTimer(delay: number, start: () => void) {
	let timer: ReturnType<typeof setTimeout> | undefined;
	let pending: "change" | "periodic" | undefined;
	function reset() {
		clearTimeout(timer);
		timer = undefined;
		pending = undefined;
	}
	function schedule(reading: boolean, reason?: "periodic") {
		if (reading) {
			if (reason) pending ??= reason;
			else pending = "change";
			return;
		}
		if (pending === "periodic") {
			if (reason) return;
			reset();
		}
		timer ??= setTimeout(start, delay);
	}
	function settled() {
		if (pending) timer = setTimeout(start, delay + (pending === "periodic" ? idleRefreshMs : 0));
	}
	return { schedule, settled, reset };
}

// Open at the head *before* taking a snapshot. A retained cursor can disappear
// after restart or pruning. No replay or unbounded walk through old changes.
export function foreground(port: NativePort, scope: Scope, update: (data: SnapshotData) => void,
	lost: (error: HostError) => void) {
	let cursor: bigint | undefined;
	let reading: Promise<void> | undefined;
	const timer = refreshTimer(500, start);
	let idle: ReturnType<typeof setInterval> | undefined;
	const client = new PairedClient(port, scope, stop, start);
	function start() {
		return reading ??= refresh();
	}
	function stop(error: unknown) {
		if (client.signal.aborted) return;
		client.close();
		lost(error instanceof HostError ? error : new HostError("events"));
	}
	client.signal.addEventListener("abort", () => { timer.reset(); clearInterval(idle); });

	async function refresh() {
		timer.reset();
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
			if (!client.signal.aborted) timer.settled();
		}
	}
	client.subscribe((_, reason) => timer.schedule(!!reading, reason));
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
