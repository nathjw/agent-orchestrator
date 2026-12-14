import { mkdtemp } from "node:fs/promises";
import { join } from "node:path";
import type { ClientUpdate } from "../../shared/client-update";
import { acknowledge, activate } from "./activation";
import { removeTree, stage, type Installation } from "./install";
import { LoginRequired } from "./native";
import { resolveRelease, type Release } from "./releases";

const interval = 6 * 60 * 60_000;

export class ClientUpdater {
	state: ClientUpdate = { phase: "idle" };
	private timer?: NodeJS.Timeout;
	private backoff = 60_000;
	private startup?: Promise<void>;
	private checking = false;
	private deferred = false;
	private release?: Release;

	constructor(private install: Installation, private desktop: {
		notify: (state: ClientUpdate) => void;
		save: (drafts?: string) => Promise<void>;
		clear: () => Promise<void>;
		exit: () => void;
	}) {}

	get busy() {
		return !["idle", "failed", "available"].includes(this.state.phase);
	}

	private publish(state: ClientUpdate) {
		this.state = state;
		this.desktop.notify(state);
	}

	async ready() {
		this.startup ??= this.initialize();
		await this.startup;
		return this.state;
	}

	private async initialize() {
		try {
			if (await acknowledge(this.install)) {
				this.publish({ phase: "failed", reason: "launch" });
				this.schedule(interval);
			} else void this.check();
		} catch {
			this.publish({ phase: "failed", reason: "install" });
		}
	}

	private schedule(ms: number) {
		clearTimeout(this.timer);
		this.timer = setTimeout(() => void this.check(), ms);
		this.timer.unref();
	}

	private async check(retry = false) {
		if (this.checking || this.busy) return;
		this.checking = true;
		this.deferred = false;
		try {
			const { access, target, current } = this.install;
			const release = await resolveRelease(access, target, current);
			if (this.deferred) return;
			this.release = release;
			this.backoff = 60_000;
			if (this.release) this.publish({ phase: "available", tag: this.release.identity.tag });
			else this.publish({ phase: "idle" });
			this.schedule(interval);
		} catch (error) {
			if (this.deferred) return;
			// Background network outages should not interrupt work.
			if (retry || (error instanceof LoginRequired && this.state.phase === "idle")) {
				this.publish({ phase: "failed", reason: error instanceof LoginRequired ? "login" : "check" });
			}
			this.schedule(this.backoff);
			this.backoff = Math.min(interval, this.backoff * 2);
		} finally {
			this.checking = false;
		}
	}

	later() {
		if (this.busy || this.state.phase === "idle") return;
		this.deferred = true;
		this.release = undefined;
		this.publish({ phase: "idle" });
		this.schedule(interval);
	}

	async apply(offeredTag?: string, drafts?: string) {
		if (this.checking || (this.state.phase !== "available" && this.state.phase !== "failed")) return;
		// A tagless Retry only repeats discovery. Match the version actually
		// displayed when the user accepted, even if a check just completed.
		const tag = this.state.tag;
		if (!tag && !offeredTag) return this.check(true);
		if (!tag || tag !== offeredTag || this.release?.identity.tag !== tag) return;
		clearTimeout(this.timer);
		const release = this.release;
		this.publish({ phase: "saving", tag });
		let scratch: string | undefined;
		let saved = false;
		try {
			await this.desktop.save(drafts);
			saved = true;
			scratch = await mkdtemp(join(this.install.root, ".update-"));
			this.publish({ phase: "downloading", tag });
			const folder = await stage(this.install, release, scratch, percent => {
				this.publish(percent === undefined ? { phase: "verifying", tag } : { phase: "downloading", tag, percent });
			});
			this.publish({ phase: "restarting", tag });
			await activate(this.install, tag, folder);
		} catch (error) {
			await this.desktop.clear().catch(() => {});
			this.publish({ phase: "failed", tag, reason: !saved ? "drafts" :
				error instanceof LoginRequired ? "login" : "install" });
			this.schedule(interval);
			return;
		} finally {
			if (scratch) await removeTree(scratch);
		}
		this.desktop.exit();
	}
}
