import { hostname } from "node:os";
import { RemoteRegistry } from "../main/remote-registry";
import { findRemote, toHostViews } from "../main/remotes-ipc";
import {
	IncompatibleRemoteVersionError,
	pairDevice,
	probeRemote,
	readAuthErrorCode,
	readRemoteIdentity,
	type PairDeviceResult,
	type RemoteHealth,
} from "../main/remote-request";
import {
	addRemote,
	DEVICE_TOKEN_PREFIX,
	holdsPairingPassword,
	readRemotes,
	removeRemote,
	updateRemote,
	type RemoteChanges,
	type RemoteEntry,
} from "../main/remotes-store";

type Dependencies = {
	identity?: typeof readRemoteIdentity;
	probe?: typeof probeRemote;
	pair?: typeof pairDevice;
	authErrorCode?: typeof readAuthErrorCode;
	deviceName?: string;
};

/** Manual, device-scoped connections. No AO account or local daemon exists here. */
export class ThinClientHosts {
	private tail: Promise<unknown> = Promise.resolve();
	private readonly pendingTokens = new Map<string, { secret: string; entry: RemoteEntry }>();
	private readonly identity: typeof readRemoteIdentity;
	private readonly probe: typeof probeRemote;
	private readonly pair: typeof pairDevice;
	private readonly authErrorCode: typeof readAuthErrorCode;
	private readonly deviceName: string;

	constructor(
		private readonly file: string,
		readonly registry: RemoteRegistry,
		dependencies: Dependencies = {},
	) {
		this.identity = dependencies.identity ?? readRemoteIdentity;
		this.probe = dependencies.probe ?? probeRemote;
		this.pair = dependencies.pair ?? pairDevice;
		this.authErrorCode = dependencies.authErrorCode ?? readAuthErrorCode;
		this.deviceName = dependencies.deviceName ?? hostname();
	}

	private ordered<T>(operation: () => Promise<T>): Promise<T> {
		const result = this.tail.then(operation, operation);
		this.tail = result.catch(() => undefined);
		return result;
	}

	list() {
		return this.ordered(async () => toHostViews(await readRemotes(this.file)));
	}

	private async checkedProbe(entry: RemoteEntry): Promise<RemoteHealth> {
		if (!entry.hostId) throw new Error("Pair this host again to record its identity.");
		try {
			if ((await this.identity(entry)) !== entry.hostId)
				throw new Error("Remote host identity changed; connection refused.");
		} catch (error) {
			if (error instanceof IncompatibleRemoteVersionError) return "incompatible";
			// Identity mismatches fail closed, even when a proxy was already connected.
			throw error;
		}
		return this.probe(entry);
	}

	private async pairEntry(entry: RemoteEntry): Promise<{ entry: RemoteEntry; kind: PairDeviceResult["kind"] }> {
		const result = await this.pair(entry, entry.password, { name: this.deviceName, platform: process.platform });
		if (result.kind !== "paired") return { entry, kind: result.kind };
		const paired: RemoteEntry = {
			label: entry.label,
			url: entry.url,
			hostId: entry.hostId,
			password: result.token,
			...(result.credential === "password" ? { fallbackPassword: entry.password } : {}),
		};
		return { entry: paired, kind: result.kind };
	}

	private async save(
		input: Pick<RemoteEntry, "label" | "url" | "password">,
		expectedHostId?: string,
	): Promise<RemoteHealth> {
		const label = input.label.trim();
		const url = input.url.trim().replace(/\/+$/, "");
		if (!label || !url || !input.password)
			throw new Error("A host name, address, and pairing credential are required.");
		let hostId: string;
		try {
			hostId = await this.identity({ url });
		} catch (error) {
			return error instanceof IncompatibleRemoteVersionError ? "incompatible" : "offline";
		}
		if (expectedHostId && hostId !== expectedHostId)
			throw new Error("Remote host identity changed; connection refused.");
		const pending = this.pendingTokens.get(hostId);
		const paired =
			pending?.secret === input.password
				? { entry: { ...pending.entry, label, url }, kind: "paired" as const }
				: await this.pairEntry({ label, url, password: input.password, hostId });
		if (paired.kind === "unauthorized" || paired.kind === "offline") return paired.kind;
		// Keep a token issued for a spent one-time code until its health check succeeds.
		if (paired.kind === "paired") this.pendingTokens.set(hostId, { secret: input.password, entry: paired.entry });
		const health = await this.checkedProbe(paired.entry);
		if (health !== "online") return health;
		const old = (await readRemotes(this.file)).find((entry) => entry.hostId === hostId);
		await addRemote(this.file, paired.entry);
		this.pendingTokens.delete(hostId);
		if (old) await this.registry.disconnect(old.url);
		await this.registry.disconnect(url);
		return health;
	}

	add(input: Pick<RemoteEntry, "label" | "url" | "password">) {
		return this.ordered(() => this.save(input));
	}

	update(url: string, changes: RemoteChanges) {
		return this.ordered(async () => {
			const current = await findRemote(this.file, url);
			if (changes.password)
				return this.save(
					{ label: changes.label ?? current.label, url: changes.url ?? url, password: changes.password },
					current.hostId,
				);
			const next = {
				...current,
				label: changes.label?.trim() || current.label,
				url: changes.url?.trim().replace(/\/+$/, "") || current.url,
			};
			const health = await this.checkedProbe(next);
			if (health !== "online") return health;
			await updateRemote(this.file, url, { label: next.label, url: next.url });
			await this.registry.disconnect(url);
			return health;
		});
	}

	remove(url: string) {
		return this.ordered(async () => {
			const saved = await findRemote(this.file, url);
			await removeRemote(this.file, url);
			if (saved.hostId) this.pendingTokens.delete(saved.hostId);
			await this.registry.disconnect(url);
		});
	}

	connect(url: string, hostId?: string) {
		return this.ordered(async () => {
			let entry = await findRemote(this.file, url, hostId);
			try {
				let health = await this.checkedProbe(entry);
				// Match upstream's rollback behavior; a revoked device token alone must
				// never cause a retry with the pairing password.
				if (
					health === "unauthorized" &&
					entry.password.startsWith(DEVICE_TOKEN_PREFIX) &&
					entry.fallbackPassword &&
					(await this.authErrorCode(entry)) === "BAD_PASSWORD"
				) {
					const fallback = { ...entry, password: entry.fallbackPassword, fallbackPassword: undefined };
					if ((await this.checkedProbe(fallback)) === "online") {
						entry = await updateRemote(this.file, url, { password: fallback.password });
						health = "online";
					}
				}
				if (health !== "online") throw new Error(`host ${url} is ${health}`);
				if (holdsPairingPassword(entry) && !this.registry.connected(entry)) {
					const paired = await this.pairEntry(entry);
					if (paired.kind === "paired")
						entry = await updateRemote(this.file, url, {
							password: paired.entry.password,
							fallbackPassword: paired.entry.fallbackPassword,
						});
				}
				return await this.registry.connect(entry);
			} catch (error) {
				await this.registry.disconnect(url);
				throw error;
			}
		});
	}

	disconnect(url: string) {
		return this.ordered(() => this.registry.disconnect(url));
	}
}
