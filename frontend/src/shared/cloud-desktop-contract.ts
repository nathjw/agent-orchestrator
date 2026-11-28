export interface CloudCpProxyRequestInit {
	baseUrl: string;
	path: string;
	method: string;
	headers?: Record<string, string>;
	body?: string;
}

export interface CloudCpProxyResponse {
	status: number;
	headers: Record<string, string>;
	body: string;
}

/**
 * A request whose body or response is bytes: a session attachment's upload or
 * download. The text channel above cannot carry binary.
 */
export interface CloudCpProxyBinaryRequestInit {
	baseUrl: string;
	path: string;
	method: string;
	headers?: Record<string, string>;
	body?: Uint8Array;
	/** Names the request for cloudCp:cancelBinary; one the renderer chose. */
	requestId?: string;
	/** How long the request may take, at most MAX_CLOUD_CP_BINARY_TIMEOUT_MS. */
	timeoutMs?: number;
}

export interface CloudCpProxyBinaryResponse {
	status: number;
	headers: Record<string, string>;
	body: Uint8Array;
}

export type CloudCpStreamEvent =
	| { type: "chunk"; data: string }
	| { type: "end" }
	| { type: "error"; message: string };


export interface LocalRegisterInput {
	cpUrl: string;
	email: string;
	displayName: string;
	password: string;
	orgSlug: string;
	orgName: string;
}

export interface LocalLoginInput {
	cpUrl: string;
	email: string;
	password: string;
}
