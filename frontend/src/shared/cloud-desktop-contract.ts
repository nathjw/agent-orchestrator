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


export interface PushFolderInput {
	/** The local folder, an absolute path. */
	folder: string;
	/** The repository's push path from the control plane, relative to it (pushPath). */
	pushPath: string;
	/** The branch to create; the repository's default branch. */
	branch: string;
}

export type PushFolderErrorCode =
	| "invalid_request"
	| "signed_out"
	| "folder_unavailable"
	| "folder_too_large"
	| "folder_has_repositories"
	| "shallow_repository"
	| "lfs_unsupported"
	| "file_too_large"
	| "workflows_refused"
	| "git_unavailable"
	| "import_failed"
	| "push_failed"
	| "push_forbidden"
	| "branch_exists"
	| "secret_files";

export type PushFolderResult =
	/** leftOut: the files with credentials an import did not upload (secretPathKind, contentHoldsSecret). */
	| { status: "pushed"; branch: string; commit: string; source: "head" | "import"; leftOut: string[] }
	| PushFolderFailure;

/** files: for secret_files, the secret-looking files the folder's history holds. */
export type PushFolderFailure = { status: "error"; code: PushFolderErrorCode; message: string; files?: string[] };

/**
 * What uploading a folder would do, before anything is uploaded: whether its
 * commit or its files go, and the secret-looking files an import leaves out.
 * A repository whose history holds secret-looking files is a secret_files error.
 */
export type PushFolderPreview =
	/** branch: for a repository folder ("head"), its checked-out branch; absent when HEAD is detached. */
	| { status: "ok"; source: "head" | "import"; branch?: string; leftOut: string[] }
	| PushFolderFailure;
