export const workspaceLimit = 131072;

export const messages = {
	STALE: "Last known host. Reconnect to verify access.",
	ONLINE: "Verified",
	OFFLINE: "Host unreachable. Check the address, phone network access and VPN or forward.",
	IDENTITY: "Host identity couldn’t be verified. Check the address and authenticated secondary port. Redirects are blocked.",
	INCOMPATIBLE: "Incompatible API. Update AO on this phone and the host.",
	DENIED: "Access denied. Check Android app network permissions and host access, then try again.",
	LOCKED: "Host temporarily locked. Wait a minute before trying again.",
	REVOKED: "This phone was revoked. Forget the host here, then pair with a fresh code.",
	INVALID_CODE: "Incorrect, expired or already used code. Request a fresh code on the host.",
	LIMIT: "Device or host limit reached. Remove an unused pairing and request a new code.",
	DUPLICATE: "Already paired. Open the saved host to reconnect or change its address.",
	LABEL: "Enter a host name of up to 50 characters without tabs or other control characters.",
	ADDRESS: "Enter a host and port without a path, credentials, query or fragment.",
	TRUST: "Confirm you trust this connection before using HTTP.",
	STORAGE: "Secure storage unavailable. Check the phone and reopen AO. A new pairing may need a fresh code.",
	CANCELLED: "Cancelled",
	UNCERTAIN: "Pairing result unknown. Check the device list on the host before requesting a fresh code.",
	TLS: "Secure connection failed. Check the host name and certificate.",
};
export type Status = keyof typeof messages;
export interface Host { handle: string; label: string; address: string; status: Status }
export interface Snapshot { hosts: Host[]; active: string; workspace?: string; editor?: string }
export interface Result { coldLaunch?: boolean; generation?: string; snapshot?: Snapshot; error: Status | ""; view?: string }

export function parseResult(value: unknown): Result {
	const invalid = new Error("Invalid host response");
	if (!value || typeof value !== "object") throw invalid;
	const { hosts, active, workspace, editor, error, ...other } = value as Snapshot & { error: Status | "" };
	if (Object.keys(other).length || !(error === "" || typeof error === "string" && Object.hasOwn(messages, error))) throw invalid;
	if (error && hosts === undefined && active === undefined) return { error };
	if (!Array.isArray(hosts) || hosts.length > 32 || typeof active !== "string") throw invalid;
	const handles = new Set<string>();
	for (const host of hosts) {
		if (!host || Object.keys(host).sort().join() !== "address,handle,label,status" ||
			typeof host.handle !== "string" || !/^[a-f0-9-]{36}$/.test(host.handle) || handles.has(host.handle) ||
			typeof host.label !== "string" || typeof host.address !== "string" ||
			typeof host.status !== "string" || !Object.hasOwn(messages, host.status)) throw invalid;
		handles.add(host.handle);
	}
	if (hosts.length ? !handles.has(active) : active !== "") throw invalid;
	// Every native snapshot with an active host must include its workspace,
	// even if a previous select committed without delivering its reply.
	if ((active || workspace !== undefined) && (typeof workspace !== "string" || workspace.length > workspaceLimit)) throw invalid;
	if (editor !== undefined && (typeof editor !== "string" || editor.length > 4096)) throw invalid;
	return { snapshot: { hosts, active, workspace, editor }, error };
}

// Future screens own data inside the handle scope. Invalidating it cancels
// in-flight work and clears even references retained by a retiring screen.
export class HostScopes {
	private readonly scopes = new Map<string, {
		controller: AbortController;
		cache: Map<string, unknown>;
		drafts: Map<string, string>;
	}>();

	get(handle: string) {
		const scope = this.scopes.get(handle);
		if (!scope) return;
		return { signal: scope.controller.signal, cache: scope.cache, drafts: scope.drafts };
	}

	sync({ hosts }: Snapshot) {
		const valid = new Set(hosts.filter(h => h.status !== "REVOKED").map(h => h.handle));
		for (const [handle, scope] of this.scopes) {
			if (valid.has(handle)) continue;
			this.scopes.delete(handle);
			scope.controller.abort();
			scope.cache.clear();
			scope.drafts.clear();
		}
		for (const handle of valid) {
			if (!this.scopes.has(handle)) {
				this.scopes.set(handle, { controller: new AbortController(), cache: new Map(), drafts: new Map() });
			}
		}
	}
}
