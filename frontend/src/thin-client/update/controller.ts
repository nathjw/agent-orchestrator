import { mkdtemp } from "node:fs/promises";
import { join } from "node:path";
import type { ClientCheck, ClientUpdate } from "../../shared/client-update";
import { acknowledge, activate } from "./activation";
import { removeTree, stage, type Installation } from "./install";
import { LoginRequired } from "./native";
import { GitHubAccessError, resolveRelease, type Release } from "./releases";

const interval = 30 * 60_000;

export class ClientUpdater {
	state: ClientUpdate = { phase: "idle" };
	status: ClientCheck;
	private timer?: NodeJS.Timeout;
	private backoff = 60_000;
	private startup?: Promise<void>;
	private checking?: Promise<void>;
	private dismissedTag?: string;
	private deferred = false;
	private release?: Release;

	constructor(private install: Installation, private desktop: {
		notify: (state: ClientUpdate) => void;
		report: (status: ClientCheck) => void;
		online: () => boolean;
		save: (drafts?: string) => Promise<void>;
		clear: () => Promise<void>;
		exit: () => void;
	}) {
		this.status = { mode: "managed", installedTag: install.current };
	}

	private report(status: ClientCheck) {
		this.status = status;
		this.desktop.report(status);
	}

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
			this.report({ ...this.status, mode: "invalid" });
			this.publish({ phase: "failed", reason: "install" });
		}
	}

	private schedule(ms: number, status = this.status) {
		clearTimeout(this.timer);
		this.timer = setTimeout(() => void this.check(), ms);
		this.timer.unref();
		this.report({ ...status, checking: false, nextCheckAt: Date.now() + ms });
	}

	async checkNow() {
		// Only ready() may acknowledge a trial after draft restoration.
		if (!this.startup) throw new Error("Client update startup incomplete.");
		await this.startup;
		this.dismissedTag = undefined;
		await this.check();
	}

	private check() {
		if (this.busy || this.status.mode !== "managed") return;
		this.checking ??= this.discover().finally(() => { this.checking = undefined; });
		return this.checking;
	}

	private async discover() {
		clearTimeout(this.timer);
		this.deferred = false;
		this.report({ ...this.status, checking: true, nextCheckAt: undefined, error: undefined });
		try {
			const { access, target, current } = this.install;
			const release = await resolveRelease(access, target, current);
			if (this.deferred) return;
			this.release = release;
			this.backoff = 60_000;
			const tag = release?.identity.tag;
			this.schedule(interval, { ...this.status, checkedAt: Date.now(), offeredTag: tag });
			if (tag && tag !== this.dismissedTag) this.publish({ phase: "available", tag });
			else this.publish({ phase: "idle" });
		} catch (error) {
			if (this.deferred) return;
			this.release = undefined;
			const reason = error instanceof LoginRequired ? "login" :
				error instanceof GitHubAccessError ? "github" : !this.desktop.online() ? "offline" : "check";
			this.schedule(this.backoff, { ...this.status, error: reason });
			this.backoff = Math.min(15 * 60_000, this.backoff * 2);
			if (this.state.phase !== "idle") this.publish({ phase: "idle" });
		}
	}

	later() {
		if (this.busy || this.state.phase === "idle") return;
		this.deferred = true;
		this.dismissedTag = this.state.tag;
		this.release = undefined;
		this.publish({ phase: "idle" });
		if (this.status.mode === "managed") this.schedule(interval);
	}

	async apply(offeredTag?: string, drafts?: string) {
		if (this.checking || (this.state.phase !== "available" && this.state.phase !== "failed")) return;
		// A tagless Retry only repeats discovery. Match the version actually
		// displayed when the user accepted, even if a check just completed.
		const tag = this.state.tag;
		if (!tag && !offeredTag) return this.checkNow();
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
