import { getApiBaseUrl, daemonFetch as fetchDaemonResponse } from "./api-client";

export interface GitHubStatusResponse {
	connected: boolean;
	/** GitHub username AO is signed in as; absent when it could not be resolved. */
	login?: string;
}

export class GitHubDaemonError extends Error {
	constructor(
		message: string,
		readonly status: number,
		readonly code?: string,
	) {
		super(message);
		this.name = "GitHubDaemonError";
	}
}

async function daemonFetch<T>(path: string): Promise<T> {
	const baseUrl = getApiBaseUrl();
	if (!baseUrl) throw new Error("Daemon is not running.");
	// Use the shared transport without consuming the error response.
	const res = await fetchDaemonResponse(new Request(`${baseUrl}${path}`));
	if (!res.ok) {
		const body = await res.json().catch(() => ({}));
		const message = typeof body?.message === "string" ? body.message : typeof body?.error === "string" ? body.error : `Request failed (${res.status})`;
		const code = typeof body?.code === "string" ? body.code : undefined;
		throw new GitHubDaemonError(message, res.status, code);
	}
	return (await res.json()) as T;
}

export async function getGitHubStatus(): Promise<GitHubStatusResponse> {
	return daemonFetch<GitHubStatusResponse>("/api/v1/github/status");
}
