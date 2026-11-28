// Typed client for the cloud control plane's renderer-facing v0 surface
// (`/api/cloud/v1/*`). The transport is injected — `getToken` supplies the
// WorkOS bearer token and `fetchImpl` can be `window.fetch` today or an
// Electron-main-proxied fetch later — so this module never imports Electron
// APIs. Every call attaches `Authorization: Bearer <token>`; a 401 (or a
// missing token) surfaces as `CloudCpAuthError`, any other non-2xx as
// `CloudCpError` carrying the status and the control plane's envelope fields.
// No retries in v0: callers own retry policy.

import { CloudCpAuthError, CloudCpError } from "./errors";
import { createSseFrameParser } from "./sse";
import type {
	CloudCpAgentProvider,
	CloudCpCancelTurnResponse,
	CloudCpPromptSuggestionRequest,
	CloudCpPromptSuggestionResponse,
	CloudCpChatModelsResponse,
	CloudCpClientEvent,
	CloudCpCreateOrganizationRequest,
	CloudCpCreateOrganizationResponse,
	CloudCpCreateStandaloneAgentRequest,
	CloudCpProjectListQuery,
	CloudCpStandaloneAgentResponse,
	CloudCpCreateProjectRequest,
	CloudCpCreateSessionRequest,
	CloudCpErrorEnvelope,
	CloudCpListQuery,
	CloudCpListSessionsQuery,
	CloudCpMeResponse,
	CloudCpBillingSummary,
	CloudCpProjectDeletedResponse,
	CloudCpProjectListResponse,
	CloudCpProjectResponse,
	CloudCpSessionPullRequestsResponse,
	CloudCpSessionReviewState,
	CloudCpProjectSettingsRequest,
	CloudCpProjectEnvironment,
	CloudCpProjectIntakeStatus,
	CloudCpProviderConnectionsResponse,
	CloudCpGitHubReposResponse,
	CloudCpStartGitHubInstallationResponse,
	CloudCpGitHubInstallationsResponse,
	CloudCpSyncGitHubInstallationResponse,
	CloudCpGitHubRepositoriesPage,
	CloudCpSendMessageRequest,
	CloudCpSendMessageResponse,
	CloudCpSteerTurnResponse,
	CloudCpEditQueuedMessageRequest,
	CloudCpEditQueuedMessageResponse,
	CloudCpComposerAnswer,
	CloudCpSessionChildrenResponse,
	CloudCpSessionListResponse,
	CloudCpResumeSessionResponse,
	CloudCpRetrySessionStartupResponse,
	CloudCpSessionResponse,
	CloudCpChatSearchResponse,
	CloudCpWorkspaceDiff,
	CloudCpWorkspaceDiffFileDetail,
	CloudCpWorkspaceReviewDiffsRequest,
	CloudCpWorkspaceReviewDiffsResponse,
	CloudCpWorkspaceReviewFileQuery,
	CloudCpWorkspaceReviewFileResponse,
	CloudCpWorkspaceReviewResponse,
	CloudCpWorkspaceReviewRevisionQuery,
	CloudCpWorkspaceReviewRevisionResponse,
	CloudCpWorkspaceReviewSearchQuery,
	CloudCpWorkspaceReviewSearchResponse,
	CloudCpWorkspaceReviewTreeResponse,
	CloudCpWorkspaceReviewWriteRequest,
	CloudCpWorkspaceReviewWriteResponse,
	CloudCpUpdateProjectRequest,
} from "./types";

const API_PREFIX = "/api/cloud/v1";

export interface CloudCpClientOptions {
	/** Control-plane origin, e.g. "https://cloud.example.com". A trailing slash is tolerated. */
	baseUrl: string;
	/** Returns the current bearer token, or null when signed out. Called per request. */
	getToken: () => Promise<string | null>;
	/** Transport override; defaults to the global fetch. */
	fetchImpl?: typeof fetch;
	/**
	 * Called whenever a request is rejected with 403. A 403 from the control
	 * plane means the caller is not a member of the org the request was scoped
	 * to ("You do not have access to this organization") — i.e. the app's
	 * selected org is stale (membership changed). The renderer wires this to
	 * re-resolve the current org so callers stop hammering a dead org.
	 */
	onForbidden?: () => void;
	/** Called when the control plane refuses work for plan reasons (no plan, slots full, usage limit). */
	onPlanRefused?: (code: string) => void;
}

export interface CloudCpRequestOptions {
	signal?: AbortSignal;
}

/**
 * Options for a session workspace call (/sessions/{id}/workspace/*). In a
 * multi-repository session, `repository` is the folder name of one of the
 * session's additional repositories (from the review summary's
 * `repositories`); absent means the main repository.
 */
export interface CloudCpWorkspaceRequestOptions extends CloudCpRequestOptions {
	repository?: string;
}

/**
 * Options for calls the control plane requires an `Idempotency-Key` header on
 * (create project, create session, send message). A random UUID is generated
 * when the caller does not pin one; pin it to make client-side retries safe.
 */
export interface CloudCpMutationOptions extends CloudCpRequestOptions {
	idempotencyKey?: string;
}

export interface CloudCpSessionEventsOptions {
	/** Invoked once per parsed event, in stream order. */
	onEvent: (event: CloudCpClientEvent) => void;
	/** Invoked on setup or mid-stream failure. Aborts via `signal` are silent. */
	onError?: (error: CloudCpError) => void;
	/** Aborting closes the stream and resolves the subscription promise. */
	signal?: AbortSignal;
	/** Resume strictly after this sequence; omit to replay from the beginning. */
	after?: number;
}

export interface CloudCpClient {
	me(options?: CloudCpRequestOptions): Promise<CloudCpMeResponse>;
	createOrganization(
		body: CloudCpCreateOrganizationRequest,
		options?: CloudCpRequestOptions,
	): Promise<CloudCpCreateOrganizationResponse>;

	listProjects(
		orgId: string,
		query?: CloudCpProjectListQuery,
		options?: CloudCpRequestOptions,
	): Promise<CloudCpProjectListResponse>;
	createProject(
		orgId: string,
		body: CloudCpCreateProjectRequest,
		options?: CloudCpMutationOptions,
	): Promise<CloudCpProjectResponse>;
	getProject(orgId: string, projectId: string, options?: CloudCpRequestOptions): Promise<CloudCpProjectResponse>;
	updateProjectSettings(orgId: string, projectId: string, body: CloudCpProjectSettingsRequest, options?: CloudCpRequestOptions): Promise<CloudCpProjectResponse>;
	/** GET /orgs/{orgId}/projects/{projectId}/environment: values only for an owner or admin. */
	getProjectEnvironment(orgId: string, projectId: string, options?: CloudCpRequestOptions): Promise<CloudCpProjectEnvironment>;
	/** PUT /orgs/{orgId}/projects/{projectId}/environment: replaces them as a whole; owners and admins only. */
	putProjectEnvironment(orgId: string, projectId: string, variables: Record<string, string>, options?: CloudCpRequestOptions): Promise<CloudCpProjectEnvironment>;
	getProjectIntakeStatus(orgId: string, projectId: string, options?: CloudCpRequestOptions): Promise<CloudCpProjectIntakeStatus>;
	updateProject(
		orgId: string,
		projectId: string,
		body: CloudCpUpdateProjectRequest,
		options?: CloudCpRequestOptions,
	): Promise<CloudCpProjectResponse>;
	deleteProject(
		orgId: string,
		projectId: string,
		options?: CloudCpRequestOptions,
	): Promise<CloudCpProjectDeletedResponse>;

	listSessions(
		orgId: string,
		query?: CloudCpListSessionsQuery,
		options?: CloudCpRequestOptions,
	): Promise<CloudCpSessionListResponse>;
	createSession(
		orgId: string,
		body: CloudCpCreateSessionRequest,
		options?: CloudCpMutationOptions,
	): Promise<CloudCpSessionResponse>;
	getSession(orgId: string, sessionId: string, options?: CloudCpRequestOptions): Promise<CloudCpSessionResponse>;
	/** Chat messages across the organization's sessions the caller can see that contain query. */
	searchChats(orgId: string, query: { query: string; limit?: number }, options?: CloudCpRequestOptions): Promise<CloudCpChatSearchResponse>;
	/** The org's plan, its limits, and usage against them. */
	getBilling(orgId: string, options?: CloudCpRequestOptions): Promise<CloudCpBillingSummary>;
	/** Lists the sessions an orchestrator spawned, with each child's pull requests. */
	listSessionChildren(
		orgId: string,
		sessionId: string,
		query?: CloudCpListQuery,
		options?: CloudCpRequestOptions,
	): Promise<CloudCpSessionChildrenResponse>;
	listSessionPullRequests(
		orgId: string,
		sessionId: string,
		options?: CloudCpRequestOptions,
	): Promise<CloudCpSessionPullRequestsResponse>;
	getSessionReviewState(
		orgId: string,
		sessionId: string,
		options?: CloudCpRequestOptions,
	): Promise<CloudCpSessionReviewState>;
	resumeSession(
		orgId: string,
		sessionId: string,
		options?: CloudCpRequestOptions,
	): Promise<CloudCpResumeSessionResponse>;
	/** Docker-only changed-file summary for a cloud session. */
	getWorkspaceDiff(orgId: string, sessionId: string, options?: CloudCpRequestOptions): Promise<CloudCpWorkspaceDiff>;
	/** Docker-only selected-file review details for a cloud session. */
	readWorkspaceDiffFile(
		orgId: string,
		sessionId: string,
		path: string,
		options?: CloudCpRequestOptions,
	): Promise<CloudCpWorkspaceDiffFileDetail>;
	getWorkspaceReview(orgId: string, sessionId: string, options?: CloudCpWorkspaceRequestOptions): Promise<CloudCpWorkspaceReviewResponse>;
	getWorkspaceReviewTree(orgId: string, sessionId: string, path?: string, options?: CloudCpWorkspaceRequestOptions): Promise<CloudCpWorkspaceReviewTreeResponse>;
	searchWorkspaceReview(orgId: string, sessionId: string, query: CloudCpWorkspaceReviewSearchQuery, options?: CloudCpWorkspaceRequestOptions): Promise<CloudCpWorkspaceReviewSearchResponse>;
	getWorkspaceReviewFile(orgId: string, sessionId: string, query: CloudCpWorkspaceReviewFileQuery, options?: CloudCpWorkspaceRequestOptions): Promise<CloudCpWorkspaceReviewFileResponse>;
	getWorkspaceReviewDiffs(orgId: string, sessionId: string, body: CloudCpWorkspaceReviewDiffsRequest, options?: CloudCpWorkspaceRequestOptions): Promise<CloudCpWorkspaceReviewDiffsResponse>;
	getWorkspaceReviewRevision(orgId: string, sessionId: string, query: CloudCpWorkspaceReviewRevisionQuery, options?: CloudCpWorkspaceRequestOptions): Promise<CloudCpWorkspaceReviewRevisionResponse>;
	updateWorkspaceReviewFile(orgId: string, sessionId: string, body: CloudCpWorkspaceReviewWriteRequest, options?: CloudCpWorkspaceRequestOptions): Promise<CloudCpWorkspaceReviewWriteResponse>;
	/**
	 * Re-arm startup for a session whose worker never started: resets the
	 * startup window and retries bootstrap on the existing workspace. 409
	 * `startup_retry_unavailable` when the session is not retryable.
	 */
	retrySessionStartup(
		orgId: string,
		sessionId: string,
		options?: CloudCpRequestOptions,
	): Promise<CloudCpRetrySessionStartupResponse>;

	sendSessionMessage(
		orgId: string,
		sessionId: string,
		body: CloudCpSendMessageRequest,
		options?: CloudCpMutationOptions,
	): Promise<CloudCpSendMessageResponse>;
	listChatModels(orgId: string, sessionId: string, options?: CloudCpRequestOptions): Promise<CloudCpChatModelsResponse>;
	/** The next message the person could send after a settled turn; a worker that cannot suggest fails. */
	suggestChatPrompt(orgId: string, sessionId: string, body: CloudCpPromptSuggestionRequest, options?: CloudCpRequestOptions): Promise<CloudCpPromptSuggestionResponse>;
	cancelTurn(
		orgId: string,
		sessionId: string,
		turnId: string,
		options?: CloudCpRequestOptions,
	): Promise<CloudCpCancelTurnResponse>;
	steerTurn(
		orgId: string,
		sessionId: string,
		turnId: string,
		body: CloudCpSendMessageRequest,
		options?: CloudCpMutationOptions,
	): Promise<CloudCpSteerTurnResponse>;
	/** Replace a queued message's text and files before the agent starts on it; 409 TURN_NOT_QUEUED once it has. */
	editQueuedMessage(
		orgId: string,
		sessionId: string,
		turnId: string,
		body: CloudCpEditQueuedMessageRequest,
		options?: CloudCpRequestOptions,
	): Promise<CloudCpEditQueuedMessageResponse>;
	/**
	 * Steer a message still queued into the running turn (offering queued-steer). Answers the
	 * steer request; chat.turn_steered or chat.turn_steer_failed naming the turn follows.
	 */
	steerQueuedMessage(
		orgId: string,
		sessionId: string,
		turnId: string,
		body: { composerEpoch?: number },
		options?: CloudCpMutationOptions,
	): Promise<CloudCpSteerTurnResponse>;
	/** Take back a message still queued, never stopping a turn that left the queue; 409 TURN_NOT_QUEUED once it has (offering queued-delete). */
	deleteQueuedMessage(
		orgId: string,
		sessionId: string,
		turnId: string,
		options?: CloudCpRequestOptions,
	): Promise<CloudCpCancelTurnResponse & {
		/** The agent is taking the message as a steer: its answer decides (deleted, or delivered). */
		pending?: boolean;
	}>;
	decideChatApproval(orgId: string, sessionId: string, requestId: string, decisionId: string, options?: CloudCpRequestOptions): Promise<{ ok: boolean }>;
	/** Takes a shared session's composer lease, or renews it when already held. */
	acquireComposer(orgId: string, sessionId: string, options?: CloudCpRequestOptions): Promise<CloudCpComposerAnswer>;
	/** Extends a held grant; `typing` reports a keystroke since the last renewal. */
	renewComposer(orgId: string, sessionId: string, epoch: number, typing: boolean, options?: CloudCpRequestOptions): Promise<CloudCpComposerAnswer>;
	releaseComposer(orgId: string, sessionId: string, epoch: number, options?: CloudCpRequestOptions): Promise<CloudCpComposerAnswer>;
	/** Gets in line for the composer lease. */
	requestComposerTurn(orgId: string, sessionId: string, options?: CloudCpRequestOptions): Promise<CloudCpComposerAnswer>;
	leaveComposerQueue(orgId: string, sessionId: string, options?: CloudCpRequestOptions): Promise<CloudCpComposerAnswer>;
	/** Takes the lease from its holder (session creator, org owners and admins). */
	takeOverComposer(orgId: string, sessionId: string, options?: CloudCpRequestOptions): Promise<CloudCpComposerAnswer>;
	/** Shares the holder's draft and caret live with the session; counts as a keystroke. */
	publishComposerDraft(orgId: string, sessionId: string, epoch: number, text: string, cursor: number, options?: CloudCpRequestOptions): Promise<CloudCpComposerAnswer>;
	/**
	 * Subscribe to the session's live SSE stream. Resolves when the stream ends
	 * (server close or abort); failures are reported through `onError`, never as
	 * a rejection, so fire-and-forget callers cannot leak unhandled rejections.
	 */
	subscribeSessionEvents(orgId: string, sessionId: string, options: CloudCpSessionEventsOptions): Promise<void>;

	listUserProviderConnections(options?: CloudCpRequestOptions): Promise<CloudCpProviderConnectionsResponse>;
	/** The models a new task for this agent runs with in this organization. 409 MODEL_CATALOG_UNAVAILABLE: none for this agent. */
	listUserAgentModels(orgId: string, agent: CloudCpAgentProvider, options?: CloudCpRequestOptions): Promise<CloudCpChatModelsResponse>;
	listGitHubRepos(options?: CloudCpRequestOptions): Promise<CloudCpGitHubReposResponse>;

	// GitHub App connect flow. See the type comments in ./types for the flow.
	startGitHubInstallation(
		orgId: string,
		options?: CloudCpRequestOptions,
	): Promise<CloudCpStartGitHubInstallationResponse>;
	listGitHubInstallations(
		orgId: string,
		options?: CloudCpRequestOptions,
	): Promise<CloudCpGitHubInstallationsResponse>;
	syncGitHubInstallation(
		orgId: string,
		installationId: string,
		options?: CloudCpRequestOptions,
	): Promise<CloudCpSyncGitHubInstallationResponse>;
	listGitHubRepositories(
		orgId: string,
		query?: CloudCpListQuery,
		options?: CloudCpRequestOptions,
	): Promise<CloudCpGitHubRepositoriesPage>;
	/** A standalone agent: its own project and its one worker session (POST /orgs/{orgId}/standalone-agents). */
	createStandaloneAgent(
		orgId: string,
		body: CloudCpCreateStandaloneAgentRequest,
		options?: CloudCpMutationOptions,
	): Promise<CloudCpStandaloneAgentResponse>;
}

/** A value per key; an array repeats the key once per item. */
type QueryParams = Record<string, string | number | readonly string[] | undefined>;

interface SendOptions {
	body?: unknown;
	query?: QueryParams;
	signal?: AbortSignal;
	idempotencyKey?: string;
	accept?: string;
}

function buildUrl(baseUrl: string, path: string, query?: QueryParams): string {
	let url = `${baseUrl.replace(/\/+$/, "")}${API_PREFIX}${path}`;
	if (query !== undefined) {
		const params = new URLSearchParams();
		for (const [key, value] of Object.entries(query)) {
			if (Array.isArray(value)) {
				for (const item of value) params.append(key, item);
			} else if (value !== undefined) {
				params.set(key, String(value));
			}
		}
		const search = params.toString();
		if (search !== "") url += `?${search}`;
	}
	return url;
}

/** The `repository` query parameter of a workspace call; undefined for the main repository. */
function repositoryQuery(options: CloudCpWorkspaceRequestOptions | undefined): QueryParams | undefined {
	const repository = options?.repository?.trim();
	return repository ? { repository } : undefined;
}

/** Build one path segment from a caller-supplied identifier. */
function seg(value: string): string {
	return encodeURIComponent(value);
}

/** Error codes the control plane uses when a plan does not allow the request. */
export const PLAN_REFUSAL_CODES: ReadonlySet<string> = new Set([
	"PLAN_REQUIRED",
	"ORCHESTRATOR_SLOTS_FULL",
	"WORKER_SLOTS_FULL",
	"SESSION_LIMIT_REACHED",
	"WINDOW_LIMIT_REACHED",
	"WEEKLY_LIMIT_REACHED",
]);

/** A Retry-After header (seconds, or an HTTP date) as milliseconds from `now`. */
export function retryAfterMs(value: string | null, now = Date.now()): number | undefined {
	const header = value?.trim();
	if (!header) return undefined;
	if (/^\d+$/.test(header)) return Number(header) * 1_000;
	const at = Date.parse(header);
	return Number.isFinite(at) ? Math.max(0, at - now) : undefined;
}

async function errorFromResponse(response: Response): Promise<CloudCpError> {
	let message = `Cloud control plane request failed with status ${response.status}.`;
	let code: string | undefined;
	let requestId: string | undefined;
	try {
		const body = (await response.json()) as Partial<CloudCpErrorEnvelope> | null;
		if (typeof body?.message === "string" && body.message !== "") {
			message = body.message;
		} else if (typeof body?.error === "string" && body.error !== "") {
			message = body.error;
		}
		if (typeof body?.code === "string" && body.code !== "") code = body.code;
		if (typeof body?.requestId === "string" && body.requestId !== "") requestId = body.requestId;
	} catch {
		// Non-JSON or empty body: keep the status-derived message.
	}
	const options = { status: response.status, code, requestId, retryAfterMs: retryAfterMs(response.headers.get("retry-after")) };
	return response.status === 401 ? new CloudCpAuthError(message, options) : new CloudCpError(message, options);
}

function toCloudCpError(error: unknown): CloudCpError {
	if (error instanceof CloudCpError) return error;
	const message = error instanceof Error ? error.message : String(error);
	return new CloudCpError(message, { status: 0, cause: error });
}

function isAbortError(error: unknown): boolean {
	return error instanceof Error && error.name === "AbortError";
}

function newIdempotencyKey(): string {
	return crypto.randomUUID();
}

/**
 * A settings write without config.layout: a project is created a workspace or
 * not, and the control plane refuses any settings write that names a layout,
 * even the one the project already has.
 */
function withoutProjectLayout(body: CloudCpProjectSettingsRequest): CloudCpProjectSettingsRequest {
	if (!body.config || !("layout" in body.config)) return body;
	const { layout: _layout, ...config } = body.config as Record<string, unknown>;
	return { ...body, config: config as CloudCpProjectSettingsRequest["config"] };
}

export function createCloudCpClient(options: CloudCpClientOptions): CloudCpClient {
	const { baseUrl, getToken, onForbidden, onPlanRefused } = options;
	// Wrap the default so the global fetch is never invoked detached from its
	// realm (Chromium throws "Illegal invocation" for a bare fetch reference).
	const doFetch: typeof fetch = options.fetchImpl ?? ((input, init) => fetch(input, init));

	async function send(method: string, path: string, init: SendOptions = {}): Promise<Response> {
		const token = await getToken();
		if (token === null || token === "") {
			throw new CloudCpAuthError("No cloud control-plane token is available. Sign in and try again.", {
				status: 401,
				code: "no_token",
			});
		}
		const headers = new Headers({
			Authorization: `Bearer ${token}`,
			Accept: init.accept ?? "application/json",
		});
		if (init.body !== undefined) headers.set("Content-Type", "application/json");
		if (init.idempotencyKey !== undefined) headers.set("Idempotency-Key", init.idempotencyKey);
		const response = await doFetch(buildUrl(baseUrl, path, init.query), {
			method,
			headers,
			body: init.body === undefined ? undefined : JSON.stringify(init.body),
			signal: init.signal,
		});
		if (!response.ok) {
			// A 403 means the selected org is stale (membership changed) — notify so
			// the renderer re-resolves the current org instead of stranding every
			// org-scoped call. Fire before throwing so callers still see the error.
			if (response.status === 403) onForbidden?.();
			const error = await errorFromResponse(response);
			if (error.code && PLAN_REFUSAL_CODES.has(error.code)) onPlanRefused?.(error.code);
			throw error;
		}
		return response;
	}

	async function requestJson<T>(method: string, path: string, init: SendOptions = {}): Promise<T> {
		const response = await send(method, path, init);
		return (await response.json()) as T;
	}


	async function subscribeSessionEvents(
		orgId: string,
		sessionId: string,
		subscribeOptions: CloudCpSessionEventsOptions,
	): Promise<void> {
		const { onEvent, onError, signal, after } = subscribeOptions;
		const fail = (error: unknown): void => {
			if (signal?.aborted === true || isAbortError(error)) return;
			onError?.(toCloudCpError(error));
		};

		let response: Response;
		try {
			response = await send("GET", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/events`, {
				query: { after },
				signal,
				accept: "text/event-stream",
			});
		} catch (error) {
			fail(error);
			return;
		}
		if (response.body === null) {
			fail(
				new CloudCpError("The event stream response has no body.", {
					status: response.status,
				}),
			);
			return;
		}

		const reader = response.body.getReader();
		const decoder = new TextDecoder();
		const parser = createSseFrameParser();
		const deliver = (data: string): void => {
			let event: CloudCpClientEvent;
			try {
				event = JSON.parse(data) as CloudCpClientEvent;
			} catch {
				fail(new CloudCpError("The event stream sent a frame with malformed JSON.", { status: 200 }));
				return;
			}
			onEvent(event);
		};
		try {
			for (;;) {
				const { done, value } = await reader.read();
				if (value !== undefined) {
					for (const frame of parser.push(decoder.decode(value, { stream: true }))) deliver(frame.data);
				}
				if (done) break;
			}
			for (const frame of parser.push(decoder.decode())) deliver(frame.data);
			for (const frame of parser.flush()) deliver(frame.data);
		} catch (error) {
			fail(error);
		} finally {
			reader.releaseLock();
		}
	}

	return {
		me: (o) => requestJson("GET", "/me", { signal: o?.signal }),
		createOrganization: (body, o) => requestJson("POST", "/orgs", { body, signal: o?.signal }),

		listProjects: (orgId, query, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/projects`, {
				query: { limit: query?.limit, cursor: query?.cursor, standaloneAgents: query?.standaloneAgents },
				signal: o?.signal,
			}),
		createProject: (orgId, body, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/projects`, {
				body,
				signal: o?.signal,
				idempotencyKey: o?.idempotencyKey ?? newIdempotencyKey(),
			}),
		updateProject: (orgId, projectId, body, o) =>
			requestJson("PATCH", `/orgs/${seg(orgId)}/projects/${seg(projectId)}`, {
				body,
				signal: o?.signal,
			}),
		getProject: (orgId, projectId, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/projects/${seg(projectId)}`, { signal: o?.signal }),
		updateProjectSettings: (orgId, projectId, body, o) =>
			requestJson("PATCH", `/orgs/${seg(orgId)}/projects/${seg(projectId)}/settings`, { body: withoutProjectLayout(body), signal: o?.signal }),
		getProjectEnvironment: (orgId, projectId, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/projects/${seg(projectId)}/environment`, { signal: o?.signal }),
		putProjectEnvironment: (orgId, projectId, variables, o) =>
			requestJson("PUT", `/orgs/${seg(orgId)}/projects/${seg(projectId)}/environment`, { body: { variables }, signal: o?.signal }),
		getProjectIntakeStatus: (orgId, projectId, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/projects/${seg(projectId)}/intake`, { signal: o?.signal }),
		deleteProject: (orgId, projectId, o) =>
			requestJson("DELETE", `/orgs/${seg(orgId)}/projects/${seg(projectId)}`, {
				signal: o?.signal,
			}),

		listSessions: (orgId, query, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/sessions`, {
				query: {
					projectId: query?.projectId,
					limit: query?.limit,
					cursor: query?.cursor,
				},
				signal: o?.signal,
			}),
		createSession: (orgId, body, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/sessions`, {
				body,
				signal: o?.signal,
				idempotencyKey: o?.idempotencyKey ?? newIdempotencyKey(),
			}),
		getSession: (orgId, sessionId, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}`, { signal: o?.signal }),
		searchChats: (orgId, query, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/chat-search`, { query: { q: query.query, limit: query.limit }, signal: o?.signal }),
		getBilling: (orgId, o) => requestJson("GET", `/orgs/${seg(orgId)}/billing`, { signal: o?.signal }),
		listSessionChildren: (orgId, sessionId, query, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/children`, {
				query: { limit: query?.limit, cursor: query?.cursor },
				signal: o?.signal,
			}),
		listSessionPullRequests: (orgId, sessionId, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/pull-requests`, {
				signal: o?.signal,
			}),
		getSessionReviewState: (orgId, sessionId, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/reviews`, { signal: o?.signal }),
		resumeSession: (orgId, sessionId, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/resume`, {
				signal: o?.signal,
			}),
		getWorkspaceDiff: (orgId, sessionId, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/workspace/diff`, {
				signal: o?.signal,
			}),
		readWorkspaceDiffFile: (orgId, sessionId, path, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/workspace/file/diff`, {
				query: { path },
				signal: o?.signal,
			}),
		getWorkspaceReview: (orgId, sessionId, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/workspace/review`, {
				query: repositoryQuery(o), signal: o?.signal,
			}),
		getWorkspaceReviewTree: (orgId, sessionId, path, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/workspace/tree`, {
				query: { path, ...repositoryQuery(o) }, signal: o?.signal,
			}),
		searchWorkspaceReview: (orgId, sessionId, query, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/workspace/search`, {
				query: { query: query.query, cursor: query.cursor, limit: query.limit, mode: query.mode, ...repositoryQuery(o) }, signal: o?.signal,
			}),
		getWorkspaceReviewFile: (orgId, sessionId, query, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/workspace/review/file`, {
				query: { path: query.path, scope: query.scope, commitSha: query.commitSha, ...repositoryQuery(o) }, signal: o?.signal,
			}),
		getWorkspaceReviewDiffs: (orgId, sessionId, body, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/workspace/review/diffs`, {
				body, query: repositoryQuery(o), signal: o?.signal,
			}),
		getWorkspaceReviewRevision: (orgId, sessionId, query, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/workspace/review/revision`, {
				query: {
					path: query.path, scope: query.scope, side: query.side, workspaceVersion: query.workspaceVersion,
					expectedRevision: query.expectedRevision, commitSha: query.commitSha, ...repositoryQuery(o),
				}, signal: o?.signal,
			}),
		updateWorkspaceReviewFile: (orgId, sessionId, body, o) =>
			requestJson("PUT", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/workspace/review/file`, {
				body, query: repositoryQuery(o), signal: o?.signal,
			}),
		retrySessionStartup: (orgId, sessionId, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/startup-retry`, {
				signal: o?.signal,
			}),

		sendSessionMessage: (orgId, sessionId, body, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/messages`, {
				body,
				signal: o?.signal,
				idempotencyKey: o?.idempotencyKey ?? newIdempotencyKey(),
			}),
		listChatModels: (orgId, sessionId, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/chat-models`, { signal: o?.signal }),
		suggestChatPrompt: (orgId, sessionId, body, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/chat/prompt-suggestion`, { body, signal: o?.signal }),
		cancelTurn: (orgId, sessionId, turnId, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/turns/${seg(turnId)}/cancel`, {
				signal: o?.signal,
			}),
		steerTurn: (orgId, sessionId, turnId, body, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/turns/${seg(turnId)}/steer`, {
				body,
				signal: o?.signal,
				idempotencyKey: o?.idempotencyKey ?? newIdempotencyKey(),
			}),
		editQueuedMessage: (orgId, sessionId, turnId, body, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/turns/${seg(turnId)}/edit`, {
				body,
				signal: o?.signal,
			}),
		steerQueuedMessage: (orgId, sessionId, turnId, body, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/turns/${seg(turnId)}/steer-queued`, {
				body,
				signal: o?.signal,
				idempotencyKey: o?.idempotencyKey ?? newIdempotencyKey(),
			}),
		deleteQueuedMessage: (orgId, sessionId, turnId, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/turns/${seg(turnId)}/delete`, {
				signal: o?.signal,
			}),
		decideChatApproval: (orgId, sessionId, requestId, decisionId, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/approvals/${seg(requestId)}/decide`, {
				body: { decisionId }, signal: o?.signal,
			}),
		acquireComposer: (orgId, sessionId, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/composer/acquire`, { signal: o?.signal }),
		renewComposer: (orgId, sessionId, epoch, typing, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/composer/renew`, { body: { epoch, typing }, signal: o?.signal }),
		releaseComposer: (orgId, sessionId, epoch, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/composer/release`, { body: { epoch }, signal: o?.signal }),
		requestComposerTurn: (orgId, sessionId, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/composer/queue`, { signal: o?.signal }),
		leaveComposerQueue: (orgId, sessionId, o) =>
			requestJson("DELETE", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/composer/queue`, { signal: o?.signal }),
		takeOverComposer: (orgId, sessionId, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/composer/takeover`, { signal: o?.signal }),
		publishComposerDraft: (orgId, sessionId, epoch, text, cursor, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/sessions/${seg(sessionId)}/composer/draft`, { body: { epoch, text, cursor }, signal: o?.signal }),
		subscribeSessionEvents,

		listUserProviderConnections: (o) => requestJson("GET", "/me/providers", { signal: o?.signal }),
		listUserAgentModels: (orgId, agent, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/providers/${seg(agent)}/models`, { signal: o?.signal }),
		listGitHubRepos: (o) => requestJson("GET", "/me/github/repos", { signal: o?.signal }),

		startGitHubInstallation: (orgId, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/github/installations/start`, { signal: o?.signal }),
		listGitHubInstallations: (orgId, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/github/installations`, { signal: o?.signal }),
		syncGitHubInstallation: (orgId, installationId, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/github/installations/${seg(installationId)}/sync`, {
				signal: o?.signal,
			}),
		listGitHubRepositories: (orgId, query, o) =>
			requestJson("GET", `/orgs/${seg(orgId)}/github/repositories`, {
				query: { limit: query?.limit, cursor: query?.cursor },
				signal: o?.signal,
			}),
		createStandaloneAgent: (orgId, body, o) =>
			requestJson("POST", `/orgs/${seg(orgId)}/standalone-agents`, {
				body,
				signal: o?.signal,
				idempotencyKey: o?.idempotencyKey ?? newIdempotencyKey(),
			}),
	};
}
