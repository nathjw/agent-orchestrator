import type { components } from "../../frontend/src/api/schema";
import { HostError, type PairedClient, type WriteGuard, type Writes } from "./client";

type Intent = { [K in keyof Writes]: { operation: K; args: Writes[K] } }[keyof Writes];
type State = "ready" | "sending" | "confirmed" | "recorded" | "conflict" | "uncertain" | "rejected";
type Item = components["schemas"]["WorkQueueItem"];

export function classify(error: unknown): State {
	if (!(error instanceof HostError)) return "uncertain";
	if (error.status === 409) return "conflict";
	if (error.status >= 400 && error.status < 500 && error.status !== 408) return "rejected";
	if (error.status === 501 || error.failure === "CANCELLED") return "rejected";
	return "uncertain";
}

// Keep one instance per reviewed intent in the originating host's scope.
// Only the draft-create contract gives us an idempotent retry. Neither a
// reconnect nor a receipt check calls submit. Edits require a fresh intent.
export class WriteAttempt {
	private readonly intent: Intent;
	private pending?: Promise<State>;
	private outcome: State = "ready";
	error?: unknown;
	current?: Item;

	constructor(private readonly handle: string, intent: Intent) {
		this.intent = structuredClone(intent);
	}

	get state() { return this.outcome; }

	private check(client: PairedClient) {
		if (!client.writable || client.scope.handle !== this.handle) {
			throw new HostError(this.intent.operation, 0, undefined, undefined, "STALE");
		}
	}

	submit(client: PairedClient, retry = false): Promise<State> {
		this.check(client);
		if (this.pending) return this.pending;
		if (this.outcome !== "ready" && !(retry && this.outcome === "uncertain" && this.intent.operation === "createDraft")) {
			return Promise.resolve(this.outcome);
		}
		const guard = client.guard(this.intent.args.projectId, []);
		this.pending = this.run(client, guard).finally(() => { guard.dispose(); this.pending = undefined; });
		return this.pending;
	}

	async reconcile(client: PairedClient) {
		this.check(client);
		const { operation, args } = this.intent;
		const itemId = operation === "createDraft" ? "wq-" + args.body.clientRequestId : args.itemId;
		try {
			const result = await client.read("getWorkQueueItem", { projectId: args.projectId, itemId });
			this.check(client);
			if (result.body.item.id !== itemId || result.body.item.projectId !== args.projectId) throw new Error("Unexpected receipt");
			this.current = result.body.item;
			// A saved item may since have been edited. Surface it for inspection
			// without claiming its current fields match the original submission.
			if (operation === "createDraft" && this.outcome === "uncertain") this.outcome = "recorded";
			return result.body.item;
		} catch (error) {
			if (operation === "createDraft" && error instanceof HostError && error.status === 404 &&
				error.body?.code === "WORK_ITEM_NOT_FOUND") return undefined;
			throw error;
		}
	}

	private async run(client: PairedClient, guard: WriteGuard): Promise<State> {
		const { operation, args } = this.intent;
		// A saved draft may have moved and its original lane may no longer exist.
		if (operation === "createDraft" && this.outcome === "uncertain") {
			if (await this.reconcile(client)) return this.outcome;
		}
		const { body } = await client.read("getProjectWorkQueue", { projectId: args.projectId });
		this.check(client);
		if (!body.lanes.some(lane => lane.id === args.body.laneId && lane.projectId === args.projectId)) {
			return this.outcome = "conflict";
		}
		if (operation === "moveWorkQueueItem") {
			const item = await this.reconcile(client);
			if (!item || item.revision !== args.body.revision) return this.outcome = "conflict";
		}
		this.check(client);
		if (!guard.current()) throw new HostError(operation, 0, undefined, undefined, "STALE");
		this.error = undefined;
		this.outcome = "sending";
		try {
			if (operation === "createDraft") {
				const { body: { item } } = await client.write(operation, args, guard);
				if (item.id !== "wq-" + args.body.clientRequestId || item.projectId !== args.projectId) {
					throw new Error("Unexpected receipt");
				}
				this.current = item;
			} else {
				const { body } = await client.write(operation, args, guard);
				if (!body.ok) throw new Error("Receipt missing");
			}
			this.outcome = "confirmed";
		} catch (error) {
			this.error = error;
			this.outcome = classify(error);
			if (this.outcome !== "rejected" && client.writable) {
				try { await this.reconcile(client); } catch { /* Keep the original failure for explicit recovery. */ }
			}
		}
		if (!client.signal.aborted) client.invalidate();
		return this.outcome;
	}
}
