import { hostname } from "node:os";
import { RemoteRegistry } from "../main/remote-registry";
import { findRemote, toHostViews } from "../main/remotes-ipc";
import {
	IncompatibleRemoteVersionError,
	pairDevice,
	probeRemote,
	readRemoteIdentity,
	type RemoteHealth,
	type RemoteSaveResult,
} from "../main/remote-request";
import {
	addRemote,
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
	deviceName?: string;
};

/** Manual, device-scoped connections. No AO account or local daemon exists here. */
export class ThinClientHosts {
	private tail: Promise<unknown> = Promise.resolve();
	private readonly pendingTokens = new Map<string, { secret: string; entry: RemoteEntry }>();
	private readonly identity: typeof readRemoteIdentity;
	private readonly probe: typeof probeRemote;
	private readonly pair: typeof pairDevice;
	private readonly deviceName: string;

	constructor(
		private readonly file: string,
		readonly registry: RemoteRegistry,
		dependencies: Dependencies = {},
	) {
		this.identity = dependencies.identity ?? readRemoteIdentity;
		this.probe = dependencies.probe ?? probeRemote;
		this.pair = dependencies.pair ?? pairDevice;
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

	private async save(
		input: Pick<RemoteEntry, "label" | "url" | "password">,
		expectedHostId?: string,
	): Promise<RemoteSaveResult> {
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
		let entry: RemoteEntry;
		if (pending?.secret === input.password) {
			entry = { ...pending.entry, label, url };
		} else {
			const result = await this.pair({ url, hostId }, input.password, { name: this.deviceName, platform: process.platform });
			if (result.kind !== "paired") return result.kind;
			entry = { label, url, password: result.token, hostId };
			// A spent pairing code cannot issue another token if the health check fails.
			this.pendingTokens.set(hostId, { secret: input.password, entry });
		}
		const health = await this.checkedProbe(entry);
		if (health !== "online") return health;
		const old = (await readRemotes(this.file)).find((entry) => entry.hostId === hostId);
		await addRemote(this.file, entry);
		this.pendingTokens.delete(hostId);
		if (old) await this.registry.disconnect(old.url);
		await this.registry.disconnect(url);
		return health;
	}

	// Only a verified host at its saved address can receive an existing
	// device token. A different tunnel must prove access by pairing afresh.
	openSandbox(input: Pick<RemoteEntry, "label" | "url" | "password">) {
		return this.ordered(async () => {
			const hostId = await this.identity({ url: input.url });
			const saved = await readRemotes(this.file);
			if (saved.some(host => host.url === input.url && host.hostId !== hostId))
				return { error: "Another saved host uses this tunnel address. Check Remote hosts before reconnecting." };
			const current = saved.find(host => host.hostId === hostId);
			if (current?.url === input.url && current.password) {
				const health = await this.checkedProbe(current);
				if (health === "online") return { hostId };
				if (health !== "unauthorized") return { error: "The saved sandbox is unavailable. Check the tunnel and retry." };
			}
			if (!input.password) return { error: "Reconnect the harness to get a fresh pairing code." };
			const result = await this.save({ ...input, label: current?.label ?? input.label }, hostId);
			if (result === "online") return { hostId };
			if (result === "device-limit") return { error: "This sandbox has reached its device limit. Remove an unused device and retry." };
			if (result === "unauthorized") return { error: "Pairing code rejected. Reconnect the harness to get a fresh code." };
			return { error: "Cannot pair the sandbox. Check the tunnel and try again." };
		});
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
			const entry = await findRemote(this.file, url, hostId);
			try {
				const health = await this.checkedProbe(entry);
				if (health !== "online") throw new Error(`host ${url} is ${health}`);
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
