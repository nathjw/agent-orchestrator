import type { DraftSession } from "./draftBridge";

const fields = new Set(["draft", "title", "files", "form", "settings", "changed", "quote", "answers",
	"choice", "notes", "edits", "new", "Title-range", "Title · optional-range", "Max cost · USD-range"]);

export function draftField(name: string) {
	if (!name.startsWith("[")) return false;
	const parts = JSON.parse(name);
	return parts.length === 6 && fields.has(parts[5]);
}

// Keep the in-memory copy authoritative while a write is outstanding. One
// patch covers a synchronous form change (including index and file references).
// A later selection, deletion or replacement supersedes only its own keys.
export class DraftStore {
	readonly values = new Map<string, unknown>();
	private dirty = new Set<string>();
	private pending = new Set<Promise<void>>();
	private latest = new Map<string, number>();
	private failed = new Set<string>();
	private revision = 0;
	private migrating = false;
	private closed = false;
	private notified = false;
	warning?: { leave?: () => void };

	constructor(private session: DraftSession, private snapshot: () => string, private notify: () => void,
		private settled?: () => void) {
		for (const [key, value] of Object.entries(session.entries)) {
			if (!draftField(key)) throw new Error("Invalid field");
			this.values.set(key, JSON.parse(value));
		}
	}

	migrate(entries: Map<string, unknown>) {
		if (!entries.size) return;
		if (this.values.size) throw new Error("Conflicting phone copies");
		this.migrating = true;
		for (const [key, value] of entries) this.set(key, value);
	}

	get legacy() { return this.migrating; }

	get atRisk() { return !!(this.dirty.size || this.pending.size || this.failed.size); }

	set(key: string, value: unknown) {
		if (this.closed) return;
		if (value === undefined) this.values.delete(key);
		else this.values.set(key, value);
		this.latest.set(key, ++this.revision);
		if (this.warning?.leave) this.show();
		// A failed migration must be retried as a whole. Keep later edits
		// available to copy even before the next acknowledgement arrives.
		if (this.migrating && this.failed.size) this.failed.add(key);
		if (!this.dirty.size) queueMicrotask(() => this.flush());
		this.dirty.add(key);
	}

	private flush() {
		if (!this.dirty.size || this.migrating && this.pending.size) return;
		const migration = this.migrating;
		const keys = migration ? [...new Set([...this.failed, ...this.dirty])] : [...this.dirty];
		this.dirty.clear();
		const version = this.revision;
		const changes = Object.fromEntries(keys.map(key => [key, JSON.stringify(this.values.get(key)) ?? ""]));
		const job = this.session.write(changes, migration ? this.snapshot() : "").then(() => {
			if (migration) this.migrating = false;
			for (const key of keys) if ((this.latest.get(key) ?? Infinity) <= version) {
				this.failed.delete(key);
				this.latest.delete(key);
			}
			if (!this.failed.size) {
				this.notified = false;
				this.dismiss();
			}
		}, () => {
			for (const key of keys) if (migration || (this.latest.get(key) ?? Infinity) <= version) this.failed.add(key);
			if (migration) {
				// An edit made during the failed write belongs to the retry.
				// Leave the scheduling queue empty for the next keystroke.
				for (const key of this.dirty) this.failed.add(key);
				this.dirty.clear();
			}
			if (this.failed.size && (!this.notified || this.warning) && !this.closed) this.show(this.warning?.leave);
		}).finally(() => {
			this.pending.delete(job);
			if (migration && !this.migrating) this.flush();
			if (!this.closed && !this.atRisk) this.settled?.();
		});
		this.pending.add(job);
	}

	async durable() {
		this.flush();
		while (this.pending.size) await Promise.all(this.pending);
		if (this.failed.size && !this.warning && !this.closed) this.show();
		if (this.failed.size || this.migrating || this.closed) throw new Error("Phone copy unavailable");
	}

	private show(leave?: () => void) {
		this.notified = true;
		this.warning = { leave };
		this.notify();
	}

	dismiss = () => {
		if (!this.warning) return;
		this.warning = undefined;
		this.notify();
	};

	guard = (leave: () => void) => {
		if (this.failed.size) this.show(leave);
		else if (this.pending.size || this.dirty.size) {
			// The callback may clear a form that was pristine when Back was
			// pressed. Only that revision can still authorize the action.
			const revision = this.revision;
			const current = () => !this.closed && revision === this.revision;
			void this.durable().then(() => { if (current()) leave(); }, () => { if (current()) this.show(leave); });
		} else leave();
	};

	async retry() {
		for (const key of this.failed) this.dirty.add(key);
		try { await this.durable(); } catch { return false; }
		return true;
	}

	get unsaved() {
		return [...this.failed].flatMap(key => {
			const value = this.values.get(key);
			const field = JSON.parse(key)[5];
			if (field === "title" && typeof value === "string") return value;
			if (field === "answers" && value && typeof value === "object") {
				return Object.values(value).map(answer => Object.values(answer.values).join("\n"));
			}
			if (value && typeof value === "object" && "text" in value && typeof value.text === "string") return value.text;
			return "";
		}).filter(Boolean);
	}

	close() {
		this.flush();
		this.closed = true;
	}
}
