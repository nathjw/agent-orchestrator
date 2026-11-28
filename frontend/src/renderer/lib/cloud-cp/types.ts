// Typed contracts for the cloud control plane's renderer-facing v0 surface
// (`/api/cloud/v1/*`, WorkOS Bearer auth). Every shape below is derived from
// the Go handler request/response structs in `cloud/internal/httpapi` — do not
// add fields the control plane does not serve. Go `time.Time` fields arrive as
// RFC 3339 strings and are typed as `string` here.

/** Error envelope the control plane writes for every non-2xx response (`transport.go` errorEnvelope). */
export interface CloudCpErrorEnvelope {
	error: string;
	code: string;
	message: string;
	requestId: string;
	details?: Record<string, unknown>;
}

// ---------------------------------------------------------------------------
// Account (`auth_handlers.go`)
// ---------------------------------------------------------------------------

export interface CloudCpUser {
	id: string;
	email: string;
	displayName: string;
	authProvider: string;
}

export interface CloudCpOrganization {
	id: string;
	slug: string;
	displayName: string;
	role: string;
	/** This org's own offering (`/me` organizations[i].offering); absent on an older control plane. */
	offering?: CloudCpOffering;
	/**
	 * Whose workspace this is: "personal" (one person's own), "team" or
	 * "enterprise". Absent on an older control plane.
	 */
	kind?: string;
}

/** Sandbox providers a control plane offers (`/me` sandboxProviders). */
export interface CloudCpSandboxProviders {
	/** Every provider a session may select on this control plane. */
	available: string[];
	/** The org's default provider for a session that does not specify one; may be "". */
	default: string;
}

/**
 * How an organization pays for AO Cloud (`/me` offering.billingMode and
 * `/billing` billingMode): "self_serve" orgs buy plans through Stripe,
 * "contract" orgs are billed outside the app, and "off" means the deployment
 * has no Stripe configured.
 */
export type CloudCpBillingMode = "self_serve" | "contract" | "off";

/**
 * Which product an organization is on, derived from its allowed providers:
 * coder only is "b2b", freestyle only is "b2c", both is "both", none is "none".
 */
export type CloudCpOfferingKind = "b2b" | "b2c" | "both" | "none";

/** The active organization's effective offering (`/me` offering). */
export interface CloudCpOffering {
	/** Sandbox providers the organization may run sessions on. */
	providers: string[];
	/** The provider a project uses when it does not pick one; "" for no cloud. */
	defaultProvider: string;
	billingMode: CloudCpBillingMode;
	kind: CloudCpOfferingKind;
	/** The org's product features and the deployment's own (attachments); empty when none. */
	features: string[];
	/** The largest file one attachment may be, sent with the attachments feature. */
	maxAttachmentBytes?: number;
	/**
	 * The org holds the coder capability (WorkOS metadata capabilities=coder):
	 * it may connect its own Coder deployment, and its Coder sessions are not
	 * billed. Absent from older control planes.
	 */
	customCoder?: boolean;
	/**
	 * Cloud sessions keep artifact files. When false or absent the artifact
	 * routes do not exist and requestedOutput "artifact" is refused.
	 */
	artifacts?: boolean;
	/**
	 * A Coder session run as the dedicated ao-worker user checks out in the
	 * project's working folder (AO_CLOUD_CODER_WORKER_WORKING_FOLDER). Absent
	 * from older control planes, which is read as off: a working folder then
	 * applies only with the workspace user.
	 */
	coderWorkerWorkingFolder?: boolean;
}

/** GET /me */
export interface CloudCpMeResponse {
	user: CloudCpUser;
	organizations: CloudCpOrganization[];
	/**
	 * Present when the control plane reports its providers. A single-provider
	 * deployment lists exactly one available provider (the default).
	 */
	sandboxProviders?: CloudCpSandboxProviders;
	/**
	 * Harnesses a session can start in Chat with, as the local daemon's settings
	 * chatHarnesses. Absent on an older control plane: every harness starts in
	 * the terminal.
	 */
	chatHarnesses?: string[];
	/**
	 * Harnesses a running session can switch its coding agent to (an interface
	 * transition with targetHarness). Absent or empty on a control plane that
	 * cannot switch a session's agent.
	 */
	agentSwitchHarnesses?: string[];
	/**
	 * True when each coding agent can hold several accounts (/me/agent-accounts)
	 * and a session can move to another of them. Absent on an older control
	 * plane: one login per agent (/me/providers).
	 */
	agentAccounts?: boolean;
	/**
	 * The organization the app works in: the one the sign-in token's WorkOS
	 * organization maps to, else organizations[0]. Absent on an older control
	 * plane.
	 */
	activeOrganizationId?: string;
	/**
	 * The offering of the active organization (each org also carries its own). Absent
	 * on a control plane that predates it; the renderer then derives it (see
	 * hooks/useCloudOffering).
	 */
	offering?: CloudCpOffering;
}

// ---------------------------------------------------------------------------
// Organizations and invitations (`org_handlers.go`)
// ---------------------------------------------------------------------------

/** POST /orgs */
export interface CloudCpCreateOrganizationRequest {
	/** Workspace name, 1-80 characters. */
	displayName: string;
}

export interface CloudCpCreateOrganizationResponse {
	organization: CloudCpOrganization;
}

// ---------------------------------------------------------------------------
// Pagination (`resource_handlers.go` pageInfo / transport.go cursors)
// ---------------------------------------------------------------------------

export interface CloudCpPageInfo {
	hasMore: boolean;
	/** Opaque cursor for the next page; present only when `hasMore` is true. */
	nextCursor?: string;
}

export interface CloudCpListQuery {
	/** Page size, 1-100 (control-plane default: 50). */
	limit?: number;
	/** Opaque cursor from a previous page's `page.nextCursor`. */
	cursor?: string;
}

/**
 * GET /orgs/{orgId}/projects: the projects without the caller's standalone
 * agents ("exclude"), or only those agents ("only"). Omitted lists both; an
 * older control plane ignores it and lists every project.
 */
export interface CloudCpProjectListQuery extends CloudCpListQuery {
	standaloneAgents?: "exclude" | "only";
}

// ---------------------------------------------------------------------------
// Projects (`resource_handlers.go`)
// ---------------------------------------------------------------------------


import type { ProjectConfig, ProjectSettingsInput, ProjectEnvironment, ProjectIntakeStatus } from "../../../../../packages/cloud-client/src/types";
/** A project's environment variables; `value` only for an owner or admin (`editable`). */
export type CloudCpProjectEnvironment = ProjectEnvironment;
export type CloudCpProjectIntakeStatus = ProjectIntakeStatus;
/**
 * PATCH /orgs/{orgId}/projects/{projectId}/settings. `config.coder` accepts
 * `workspaceNamePrefix` (an empty string returns to the default `ao`) and
 * `parameters` (template parameter overrides, merged key by key); the rest of
 * a project's coder config is fixed at creation.
 */
export type CloudCpProjectSettingsRequest = Omit<ProjectSettingsInput, "config"> & {
	config?: Omit<NonNullable<ProjectSettingsInput["config"]>, "coder" | "postCreate" | "preRemove"> & {
		coder?: { workspaceNamePrefix?: string; parameters?: Record<string, string> };
		/** Setup and Cleanup steps; arrays replace the stored list and [] clears it. */
		postCreate?: CloudCpProjectScriptStep[];
		preRemove?: CloudCpProjectScriptStep[];
		/** The project's additional repositories; replaces the stored list, [] clears it. */
		repos?: CloudCpProjectRepo[];
		agentStartsIn?: CloudCpAgentStartsIn;
		/** Bring-your-own Coder working directory for this project; "" uses the connection's. */
		workingDirectory?: string;
		/** Instructions added to every worker's prompt (16 KB at most). */
		agentRules?: string;
		/** Instructions added to the orchestrator's prompt (16 KB at most). */
		orchestratorRules?: string;
	};
};

/**
 * One additional repository of a project (config.repos). Every session clones
 * it beside the main repository's checkout, in the folder named after it, and
 * checks out the session branch there too.
 */
export interface CloudCpProjectRepo {
	/** https://github.com/<owner>/<name> */
	url: string;
	branch?: string;
}

/**
 * A Setup or Cleanup step: a plain command runs in the main repository; an
 * object with `repository` (the canonical URL of one of the project's
 * repositories) runs in that repository's folder.
 */
/**
 * A stored Setup or Cleanup step: the command, or for a step in another
 * repository the command wrapped to run from that repository's folder (see
 * repoScriptCommand). The control plane also accepts {command, repository} and
 * stores it in the wrapped form.
 */
export type CloudCpProjectScriptStep = string | { command: string; repository?: string; timeoutMinutes?: number };

/** Where a project's coding agent starts: its main repository, or the folder holding every repository. */
export type CloudCpAgentStartsIn = "repository" | "parent";

export interface CloudCpProject {
	id: string;
	orgId: string;
	displayName: string;
	repositoryUrl: string;
	defaultBranch: string;
	githubRepositoryId?: string;
	config: ProjectConfig;
	/**
	 * A standalone agent's project: its owner's one worker session, with no
	 * repository. Only its owner lists it; others reach it through a share.
	 * Absent from older control planes.
	 */
	standaloneAgent?: boolean;
	createdAt: string;
	updatedAt: string;
}

/**
 * POST /orgs/{orgId}/standalone-agents (requires an Idempotency-Key header): a
 * standalone agent, the session create's body without projectId and kind. The
 * control plane makes the agent its own project and starts its one worker
 * session there. Offered when offering.features lists "standalone_agents".
 */
export type CloudCpCreateStandaloneAgentRequest = Omit<CloudCpCreateSessionRequest, "projectId" | "kind">;

export interface CloudCpStandaloneAgentResponse {
	project: CloudCpProject;
	session: CloudCpSession;
}

/** POST /orgs/{orgId}/projects (requires an Idempotency-Key header). */
export interface CloudCpCreateProjectRequest {
	/** 1-120 characters. */
	displayName: string;
	/** Must be an https URL. */
	repositoryUrl: string;
	/** 1-255 characters. */
	defaultBranch: string;
	config?: Record<string, unknown>;
	/**
	 * Optional coder dev-kit config chosen at project setup (template picker +
	 * size/startup + extra repos). Stored on the project; every coder session of
	 * the project inherits it. Absent = default template, single repo.
	 */
	coder?: CloudCpProjectCoderConfig;
}

export interface CloudCpProjectCoderConfig {
	/** Coder template UUID from GET /orgs/{orgId}/sandbox/coder/templates. Omit for the default template. */
	templateId?: string;
	/** t-shirt size the template maps to a VM SKU. Only with a non-default template. */
	size?: "small" | "medium" | "large";
	/** Optional shell snippet the template runs after checkout. Only with a non-default template. */
	startupScript?: string;
	/** Additional repositories every session of the project clones alongside the primary repo. */
	extraRepos?: CloudCpSessionRepo[];
	/**
	 * Prefix for the project's new Coder workspace names (`<prefix>-o-<id>` / `<prefix>-w-<word>-<id>`).
	 * Empty/absent keeps the default `ao`. Must match `^[a-z][a-z0-9-]{0,19}$`
	 * without a trailing `-` or a `--` run.
	 */
	workspaceNamePrefix?: string;
	/**
	 * Coder template parameter overrides (name -> value), only the values the
	 * user changed from the template default. A `list(string)` value is a JSON
	 * array string and a `bool` value is "true" or "false".
	 */
	parameters?: Record<string, string>;
}

/** PATCH /orgs/{orgId}/projects/{projectId} */
export interface CloudCpUpdateProjectRequest {
	displayName: string;
	defaultBranch: string;
}

export interface CloudCpProjectResponse {
	project: CloudCpProject;
}

export interface CloudCpProjectListResponse {
	items: CloudCpProject[];
	page: CloudCpPageInfo;
}

/** DELETE /orgs/{orgId}/projects/{projectId} responds 202: archive is asynchronous. */
export interface CloudCpProjectDeletedResponse {
	project: {
		id: string;
		deleted: boolean;
	};
}

// ---------------------------------------------------------------------------
// Sessions (`resource_handlers.go`)
// ---------------------------------------------------------------------------

export type CloudCpSessionKind = "worker" | "orchestrator";

export type CloudCpSessionMode = "read-only" | "standard" | "trusted";
export type CloudCpInterfaceMode = "tui" | "chat";

/** POST /orgs/{orgId}/sessions (requires an Idempotency-Key header). */
export interface CloudCpCreateSessionRequest {
	projectId: string;
	kind: CloudCpSessionKind;
	/** Coding-agent harness identifier (e.g. "claude-code"), 1-120 characters. */
	harness: string;
	/** 1-100 characters. */
	displayName: string;
	/** Up to 65536 bytes. */
	prompt: string;
	/** Defaults to "trusted" on the control plane when omitted. */
	mode?: CloudCpSessionMode;
	/**
	 * Coding-agent model the session launches with (harness-native id). Optional:
	 * omitted uses the harness default.
	 */
	model?: string;
	reasoningEffort?: string;
	/**
	 * Approval mode the opening prompt's turn runs with, for a session that
	 * starts in Chat. Omitted lets the worker derive it from the session's mode.
	 */
	approvalMode?: "default" | "accept-edits" | "auto" | "bypass-permissions";
	deniedCommands?: string[];
	sandboxProviderConnectionId?: string;
	/**
	 * Sandbox provider for this session. Optional: omitted uses the control
	 * plane default. When set it must be one of `sandboxProviders.available`
	 * from `/me`.
	 */
	provider?: string;
	/** "artifact" asks the agent for a file deliverable; needs offering.artifacts. */
	requestedOutput?: "artifact";
	/** Interface the session starts in. Omitted, or a harness without Chat, starts in the terminal. */
	interfaceMode?: CloudCpInterfaceMode;
	/**
	 * The user's default session interface (Settings > General), for a create
	 * without interfaceMode: the control plane resolves the session's
	 * interface from it exactly as the local daemon resolves a spawn's (an
	 * orchestrator starts in Chat where its harness can), and an orchestrator
	 * keeps it for the workers it spawns. An older control plane rejects the
	 * field.
	 */
	defaultInterfaceMode?: CloudCpInterfaceMode;
}

export interface CloudCpSessionRepo {
	url: string;
	branch?: string;
}

export interface CloudCpSession {
	id: string;
	orgId: string;
	projectId: string;
	kind: string;
	harness: string;
	reviewerHarness?: string;
	autoReviewEnabled?: boolean;
	displayName: string;
	branch: string;
	mode: string;
	/** Coding-agent model the session launched with; empty or absent means the harness default. */
	model?: string;
	/**
	 * The model the session runs now: its owner's Chat pick, else `model`.
	 * The control plane always sends it, "" for the harness default; only an
	 * older one leaves it out (read `model` then).
	 */
	currentModel?: string;
	/** The reasoning effort its turns run with now; absent for the model's default. */
	currentReasoningEffort?: string;
	interfaceMode: CloudCpInterfaceMode;
	deniedCommands: string[];
	activityState: string;
	status: string;
	runtimeConnected: boolean;
	sandboxProvider?: string;
	desiredState?: string;
	observedState?: string;
	runtimeState?: string;
	runtimeError?: string;
	/**
	 * Why the session's worker has not started yet. Set while AO is retrying
	 * startup and kept once it gives up (`runtimeState === "terminated"`);
	 * cleared once the worker connects. `message` is user-facing text.
	 */
	startupError?: CloudCpSessionStartupError;
	/**
	 * The session's workspace page on the organization's own (bring-your-own)
	 * Coder deployment, from the session's creation (the workspace may not
	 * exist yet). Absent for AO's managed
	 * Coder, other providers, and older control planes.
	 */
	coderWorkspaceUrl?: string;
	isTerminated: boolean;
	autoInjectCI?: boolean;
	autoInjectReview?: boolean;
	terminateOnPrMerge?: boolean;
	prs: CloudCpSessionPullRequest[];
	/**
	 * Highest worker epoch the session has minted for its agent terminal. It
	 * advances on every fresh worker connection (resume from idle-pause,
	 * restore, re-provision), so the terminal can key on it and re-attach to the
	 * live agent instead of the dead epoch's exited terminal. Absent/0 when no
	 * worker has connected yet.
	 */
	workerEpoch?: number;
	/** The deliverable the session was created for. */
	requestedOutput?: "artifact";
	/** The guest the session was started for, when someone the project was shared with asked its orchestrator for it. */
	requestedBy?: CloudCpPersonRef;
	/** The person who started the session; only they share its files as public links. Absent when none is on record. */
	createdByUserId?: string;
	/** What the session owns. Absent from older control planes. */
	outputType?: "none" | "pr" | "artifact" | "pr_artifact";
	/** How many committed artifact files the session has, while the deployment keeps artifacts. */
	artifactCount?: number;
	/** When the newest artifact file was committed; changes only when the files do. */
	artifactsUpdatedAt?: string;
	/** Committed artifact files returned by a session read. */
	artifactFiles?: CloudCpSessionArtifact[];
	/** Whether the caller pinned the session in their sidebar. A pin is one person's. Absent from older control planes. */
	pinned?: boolean;
	/** When the caller pinned the session; present only while pinned. */
	pinnedAt?: string;
	createdAt: string;
	updatedAt: string;
}

/** One committed artifact file of a cloud session. */
export interface CloudCpSessionArtifact {
	path: string;
	name: string;
	kind: "html" | "markdown" | "file";
	contentType: string;
	size: number;
	sha256: string;
	updatedAt: string;
	/** Set on a file the agent registered with `ao artifact add`. */
	registered?: boolean;
	/** The artifact's identity, kept when its file is renamed. */
	id?: string;
	/** The paths the artifact had before it was renamed, latest last. */
	previousPaths?: string[];
}

/** One cloud chat message that matched a search, from GET /orgs/{orgId}/chat-search. */
export interface CloudCpChatSearchHit {
	sessionId: string;
	sessionTitle: string;
	projectId: string;
	/** The matching event's sequence in the session's chat. */
	sequence: number;
	role: "user" | "assistant";
	/** The matched text around the match. */
	snippet: string;
	createdAt: string;
}

/** GET /orgs/{orgId}/chat-search */
export interface CloudCpChatSearchResponse {
	results: CloudCpChatSearchHit[];
}

/**
 * A cloud session's startup failure. Known codes: workspace_not_ready,
 * terminal_unavailable, unsupported_architecture, durable_root_unavailable,
 * worker_never_started, bootstrap_failed, workspace_build_failed,
 * workspace_create_failed, working_directory_not_durable (the project's
 * working folder is outside the Coder durable root), sandbox_unresponsive (a
 * running session's compute stopped responding and every repair failed, so
 * it was stopped); treat any other code generically.
 */
export interface CloudCpSessionStartupError {
	code: string;
	message: string;
	/** RFC 3339 time the failure was recorded. */
	at: string;
	/**
	 * Redacted diagnostics (build and agent log tails) for bring-your-own
	 * compute, where the customer can act on them. Absent otherwise.
	 */
	detail?: string;
}

/** POST /orgs/{orgId}/sessions/{sessionId}/startup-retry responds 202. */
export interface CloudCpRetrySessionStartupResponse {
	session: CloudCpSession;
}

export interface CloudCpSessionResponse {
	session: CloudCpSession;
}

export interface CloudCpSessionListResponse {
	items: CloudCpSession[];
	page: CloudCpPageInfo;
}

// ---------------------------------------------------------------------------
// Docker workspace review (`workspace_handlers.go`)
// ---------------------------------------------------------------------------

/** One changed file in a cloud workspace. */
export interface CloudCpWorkspaceDiffFile {
	path: string;
	status: "unmodified" | "modified" | "added" | "deleted" | "renamed" | "untracked" | "copied" | "changed";
	additions: number;
	deletions: number;
	binary: boolean;
}

/** Changed-file summary, compared with the session's HEAD. */
export interface CloudCpWorkspaceDiff {
	files: CloudCpWorkspaceDiffFile[];
	diffBaseRef: string;
	diffBaseSha?: string;
	truncated: { combined: boolean; stats: boolean };
}

/** Selected-file review details. */
export interface CloudCpWorkspaceDiffFileDetail extends CloudCpWorkspaceDiffFile {
	size: number;
	deleted: boolean;
	content: string;
	contentTruncated: boolean;
	diff: string;
	diffTruncated: boolean;
}

// ---------------------------------------------------------------------------
// Provider-neutral workspace review (`workspace_review_handlers.go`)
// ---------------------------------------------------------------------------

export type CloudCpWorkspaceReviewScope = "combined" | "committed" | "staged" | "unstaged" | "untracked";
export type CloudCpWorkspaceReviewStatus = "unmodified" | "modified" | "added" | "deleted" | "renamed" | "copied" | "untracked";
export type CloudCpWorkspaceReviewSide = "before" | "after";

export interface CloudCpWorkspaceReviewFileSummary {
	path: string;
	previousPath?: string;
	status: CloudCpWorkspaceReviewStatus;
	additions: number;
	deletions: number;
	size: number;
	binary: boolean;
	editable: boolean;
	fileFingerprint: string;
}

export interface CloudCpWorkspaceReviewSections {
	staged: CloudCpWorkspaceReviewFileSummary[];
	unstaged: CloudCpWorkspaceReviewFileSummary[];
	untracked: CloudCpWorkspaceReviewFileSummary[];
	committed: CloudCpWorkspaceReviewFileSummary[];
}

export interface CloudCpWorkspaceReviewCommit {
	sha: string;
	subject: string;
	author: string;
	timestamp: string;
	files: CloudCpWorkspaceReviewFileSummary[];
}

export interface CloudCpWorkspaceReviewResponse {
	workspaceVersion: string;
	compareBaseSha?: string;
	compareBaseRef?: string;
	compareMode?: "base" | "head_fallback";
	files: CloudCpWorkspaceReviewFileSummary[];
	truncated: boolean;
	sections: CloudCpWorkspaceReviewSections;
	commits: CloudCpWorkspaceReviewCommit[];
	summary: { files: number; additions: number; deletions: number };
	ahead?: number;
	behind?: number;
	/**
	 * Every repository of a multi-repository session, the main one first. The
	 * workspace endpoints take a sibling's `name` as their `repository`
	 * parameter. Absent for a single-repository session.
	 */
	repositories?: CloudCpWorkspaceRepository[];
}

/** One repository checked out in a cloud session's workspace. */
export interface CloudCpWorkspaceRepository {
	/** The folder it is checked out into; the `repository` parameter for a sibling. */
	name: string;
	/** The name to show when it differs from the folder (the main repository's own name). */
	label?: string;
	/** owner/name on GitHub, when known. */
	repository?: string;
	branch?: string;
	/** True for the project's main repository. */
	main?: boolean;
	/** False while (or when) its checkout is missing from the workspace. */
	present: boolean;
}

export interface CloudCpWorkspaceReviewFileQuery {
	path: string;
	scope?: CloudCpWorkspaceReviewScope;
	commitSha?: string;
}

export interface CloudCpWorkspaceReviewFileResponse extends CloudCpWorkspaceReviewFileSummary {
	deleted: boolean;
	imageMediaType?: string;
	content: string;
	contentTruncated: boolean;
	diff: string;
	diffTruncated: boolean;
	compareBaseSha?: string;
	compareBaseRef?: string;
	compareMode?: "base" | "head_fallback";
	workspaceVersion: string;
	historical?: boolean;
}

export interface CloudCpWorkspaceReviewDiffsRequest {
	scope: CloudCpWorkspaceReviewScope;
	paths: string[];
	contextLines: number;
	ignoreWhitespace: boolean;
	workspaceVersion?: string;
	commitSha?: string;
}

export interface CloudCpWorkspaceReviewDiffsResponse {
	workspaceVersion: string;
	groups: Array<{
		repository?: string;
		patch: string;
		truncated: boolean;
		includedPaths: string[];
		deferred: Array<{ path: string; reason: "binary" | "oversized" | "generated" | "long_line" | "budget_exceeded" }>;
		errors: Array<{ code: string; message: string }>;
	}>;
}

export interface CloudCpWorkspaceReviewRevisionQuery {
	path: string;
	scope?: CloudCpWorkspaceReviewScope;
	side?: CloudCpWorkspaceReviewSide;
	workspaceVersion?: string;
	expectedRevision?: string;
	commitSha?: string;
}

export interface CloudCpWorkspaceReviewRevisionResponse {
	path: string;
	side: CloudCpWorkspaceReviewSide;
	revision?: string;
	workspaceVersion: string;
	mediaType?: string;
	encoding?: string;
	size: number;
	exists: boolean;
	binary: boolean;
	truncated: boolean;
	content: string;
}

export interface CloudCpWorkspaceReviewTreeResponse {
	path: string;
	entries: Array<{
		name: string;
		path: string;
		type: "file" | "dir";
		status?: CloudCpWorkspaceReviewStatus;
		hasChanges?: boolean;
		size?: number;
		binary?: boolean;
	}>;
	truncated: boolean;
}

export interface CloudCpWorkspaceReviewSearchQuery {
	query: string;
	cursor?: string;
	limit?: number;
	/** "content" also returns where each file's text matches; a worker that predates it returns paths only. */
	mode?: "content";
}

export interface CloudCpWorkspaceReviewSearchResponse {
	query: string;
	results: Array<Pick<CloudCpWorkspaceReviewFileSummary, "path" | "status" | "size" | "binary" | "fileFingerprint"> & {
		/** With mode "content": the matching lines, 1-based. */
		matches?: Array<{ line: number; text: string }>;
	}>;
	nextCursor?: string;
	truncated: boolean;
}

export interface CloudCpWorkspaceReviewWriteRequest {
	path: string;
	content: string;
	expectedFileFingerprint: string;
}

export interface CloudCpWorkspaceReviewWriteResponse {
	path: string;
	content: string;
	size: number;
	fileFingerprint: string;
	workspaceVersion: string;
}

/** One pull request on a children listing (GET .../sessions/{id}/children). */
export interface CloudCpSessionPullRequest {
	url: string;
	number: number;
	state: "draft" | "open" | "merged" | "closed";
	ci: string;
	review: string;
	mergeability: string;
	failingChecks?: Array<{
		name: string;
		status: "failed" | "cancelled";
		conclusion: string;
		url?: string;
	}>;
	/** Always false today: the control plane does not track unresolved comments yet. */
	reviewComments: boolean;
	sourceBranch?: string;
	targetBranch?: string;
	updatedAt: string;
}

/** A child session as listed under its orchestrator, with its pull requests. */
export interface CloudCpSessionChild extends CloudCpSession {
	prs: CloudCpSessionPullRequest[];
}

export interface CloudCpSessionChildrenResponse {
	items: CloudCpSessionChild[];
	page: CloudCpPageInfo;
}

// ---------------------------------------------------------------------------
// Pull requests and AO reviews (`pull_request_handlers.go`)
// ---------------------------------------------------------------------------

export interface CloudCpPullRequestOpener {
	name: string;
	githubLogin?: string;
	avatarUrl?: string;
}

export interface CloudCpPullRequestSummary {
	url: string;
	htmlUrl?: string;
	number: number;
	title: string;
	state: "draft" | "open" | "merged" | "closed";
	provider: string;
	repository: string;
	author: string;
	authorAvatarUrl?: string;
	/** The person behind a pull request the AO GitHub App opened for them. */
	openedBy?: CloudCpPullRequestOpener;
	sourceBranch: string;
	targetBranch: string;
	headSha: string;
	additions: number;
	deletions: number;
	changedFiles: number;
	ci: {
		state: "unknown" | "pending" | "passing" | "failing";
		failingChecks: Array<{
			name: string;
			status: "failed" | "cancelled";
			conclusion: string;
			url?: string;
		}>;
	};
	review: {
		decision: "none" | "approved" | "changes_requested" | "review_required";
		hasUnresolvedHumanComments: boolean;
		unresolvedBy: Array<{
			reviewerId: string;
			count: number;
			links: Array<{ url?: string; reviewId?: string; file?: string; line?: number; body?: string; autoInjectReview: boolean }>;
			reviewUrl?: string;
			isBot?: boolean;
		}>;
		resolvedBy: Array<{
			reviewerId: string;
			count: number;
			links: Array<{ url?: string; reviewId?: string; file?: string; line?: number; body?: string; autoInjectReview: boolean }>;
			reviewUrl?: string;
			isBot?: boolean;
		}>;
		reviews: Array<{
			reviewerId: string;
			verdict: "none" | "approved" | "changes_requested" | "review_required";
			body?: string;
			reviewUrl?: string;
			submittedAt: string;
			isBot?: boolean;
			autoInjectReview: boolean;
		}>;
	};
	mergeability: {
		state: "unknown" | "mergeable" | "conflicting" | "blocked" | "unstable";
		reasons: string[];
		pullRequestUrl: string;
		conflictFiles: Array<{ path: string; url?: string }>;
	};
	stateChangedAt?: string;
	createdAt?: string;
	updatedAt: string;
	observedAt: string;
	ciObservedAt: string;
	reviewObservedAt: string;
}

export interface CloudCpSessionPullRequestsResponse {
	sessionId: string;
	pullRequests: CloudCpPullRequestSummary[];
	/** Pull requests the session's agent reported that AO does not track; absent from an older control plane. */
	linkedPullRequests?: CloudCpLinkedPullRequest[];
}

/** A GitHub pull request a cloud session's agent reported that AO does not track. */
export interface CloudCpLinkedPullRequest {
	url: string;
	/** owner/name */
	repository: string;
	number: number;
}

export type CloudCpAOReviewRunStatus = "running" | "complete" | "delivered" | "failed" | "cancelled";
export type CloudCpAOReviewVerdict = "" | "approved" | "changes_requested";
export type CloudCpAOReviewState = "needs_review" | "running" | "up_to_date" | "changes_requested" | "ineligible";

export interface CloudCpAOReviewRun {
	id: string;
	reviewId: string;
	sessionId: string;
	batchId: string;
	harness: string;
	triggerSource: "manual" | "auto";
	pullRequestUrl: string;
	targetSha: string;
	status: CloudCpAOReviewRunStatus;
	verdict: CloudCpAOReviewVerdict;
	body: string;
	providerReviewId: string;
	reviewerTerminalId?: string;
	/** "chat" for a review that runs as a Chat conversation (an older control plane omits it). */
	interfaceMode?: "chat";
	createdAt: string;
	deliveredAt?: string;
	autoInjectReview: boolean;
}

/** The reviewer conversation a Cloud session shows: its newest review that runs in Chat. */
export interface CloudCpReviewerSurface {
	mode: "chat";
	/** The review run whose conversation this is. */
	reviewId: string;
	harness: string;
}

export interface CloudCpPRReviewState {
	pullRequestUrl: string;
	pullRequestNumber: number;
	title: string;
	targetSha: string;
	status: CloudCpAOReviewState;
	latestRun?: CloudCpAOReviewRun;
	previousRun?: CloudCpAOReviewRun;
}

export interface CloudCpSessionReviewState {
	sessionId: string;
	reviewerHandleId?: string;
	reviewerHarness?: string;
	availableReviewerHarnesses: string[];
	reviews: CloudCpPRReviewState[];
	runs: CloudCpAOReviewRun[];
	/** Absent from an older control plane, whose reviews all run in a terminal. */
	reviewerSurface?: CloudCpReviewerSurface;
}

// ---------------------------------------------------------------------------
// Harness versions (`harness_version_handlers.go`)
// ---------------------------------------------------------------------------

export interface CloudCpListSessionsQuery extends CloudCpListQuery {
	/** Restrict the listing to one project. */
	projectId?: string;
}

/** POST /orgs/{orgId}/sessions/{sessionId}/resume accepts user resume intent. */
export interface CloudCpResumeSessionResponse {
	session: {
		id: string;
		sandboxProvider: string;
		desiredState: string;
		observedState: string;
	};
}

// ---------------------------------------------------------------------------
// Chat events (`event_handlers.go`)
// ---------------------------------------------------------------------------

/** POST /orgs/{orgId}/sessions/{sessionId}/messages (requires an Idempotency-Key header). */
export interface CloudCpSendMessageRequest {
	/** 1-65536 bytes; may be empty when the message carries attachments. */
	text: string;
	/** Files uploaded to the session (POST .../attachments) that the message carries. */
	attachmentIds?: string[];
	model?: string;
	reasoningEffort?: string;
	/** Per-turn permission mode, capped by the session and share grant. */
	mode?: "read-only" | "standard" | "trusted";
	approvalMode?: "default" | "accept-edits" | "auto" | "bypass-permissions";
	/**
	 * The composer lease grant the sender holds in a shared session. Omitted,
	 * the message is accepted only while nobody holds the lease and nobody is
	 * waiting for it; otherwise it fails with 409 COMPOSER_LOCKED.
	 */
	composerEpoch?: number;
	/** How the message reads in the transcript when `text` carries quotes or file captures inlined for the agent. */
	displayText?: string;
	/** The quotes and file captures the message attaches, as the transcript shows them (at most 64 blocks). */
	content?: Array<{ type: string }>;
}

export interface CloudCpChatModelsResponse {
	modes?: string[];
	model?: string;
	reasoningEffort?: string;
	models: Array<{
		id: string;
		displayName: string;
		description?: string;
		default: boolean;
		efforts?: string[];
		defaultEffort?: string;
		/**
		 * The approval modes a turn on this model can run, as its provider offers
		 * them. Absent from an older worker: every mode the session allows is offered.
		 */
		approvalModes?: Array<"default" | "accept-edits" | "auto" | "bypass-permissions">;
		/**
		 * The model the account's provider listed behind this entry: its own ID,
		 * or the model an alias such as "opus" resolves to. Absent when the
		 * provider did not confirm it for the account, or from an older worker.
		 */
		providerId?: string;
		/**
		 * On a session's own list, a model its worker added only so the session
		 * keeps its own selection; the account's provider did not list it.
		 */
		sessionOnly?: boolean;
	}>;
	/**
	 * Where a new task's catalog came from: a Cloud worker running this CLI
	 * version with the user's current credential, or the models the control
	 * plane's pinned CLI version supports. Absent from a session's own list,
	 * which that session's worker reported.
	 */
	source?: "worker" | "release";
	/** The harness CLI version the list is for. */
	cliVersion?: string;
	/**
	 * On a session's own list, whether its worker listed the models for the
	 * signed-in account rather than from the CLI's built-in list.
	 */
	accountListed?: boolean;
	/** On a session's own list, whether its worker marks the models it added for the session (sessionOnly). */
	sessionOnlyMarked?: boolean;
}

export interface CloudCpClientEvent {
	sessionId: string;
	sequence: number;
	type: string;
	/** Raw event payload (Go `json.RawMessage`); shape depends on `type`. */
	payload: unknown;
	createdAt: string;
}

export interface CloudCpSendMessageResponse {
	event: CloudCpClientEvent;
}

/** POST /orgs/{orgId}/sessions/{sessionId}/turns/{turnId}/cancel responds 202. */
export interface CloudCpCancelTurnResponse {
	ok: boolean;
}

/** POST steering response; guidance for the active turn was accepted. */
export interface CloudCpSteerTurnResponse {
	event: CloudCpClientEvent;
}

/**
 * POST /orgs/{orgId}/sessions/{sessionId}/turns/{turnId}/edit: a queued
 * message's new text and every file it keeps (offering feature queued-edit).
 */
export interface CloudCpEditQueuedMessageRequest {
	/** At most 65536 bytes; may be empty when the message carries attachments. */
	text: string;
	/** Files uploaded to the session that the edited message carries; one left out is dropped. */
	attachmentIds?: string[];
}

/** The chat.user_message_edited event the edit appended. */
export interface CloudCpEditQueuedMessageResponse {
	event: CloudCpClientEvent;
}

/** POST /orgs/{orgId}/sessions/{sessionId}/chat/prompt-suggestion */
export interface CloudCpPromptSuggestionRequest {
	/** The settled turn the suggestion follows; echoed back. */
	turnId: string;
	/** The conversation's most recent text messages (at most 8), oldest first. */
	messages: { role: "user" | "assistant"; text: string }[];
}

export interface CloudCpPromptSuggestionResponse {
	turnId: string;
	/** Empty when there is no clear next step. */
	prompt: string;
}

// ---------------------------------------------------------------------------
// Provider connections (`provider_handlers.go`)
// ---------------------------------------------------------------------------

/** Coding-agent providers the control plane accepts (`validAgentProvider`). */
export type CloudCpAgentProvider = "claude-code" | "codex" | "cursor" | "opencode";

export interface CloudCpProviderConnection {
	id: string;
	provider: string;
	label: string;
	config: Record<string, unknown>;
	validationState: string;
	validatedAt?: string;
	createdAt: string;
	updatedAt: string;
}

/** GET /me/providers */
export interface CloudCpProviderConnectionsResponse {
	providerConnections: CloudCpProviderConnection[];
}

/** GET /me/github/repos */
export interface CloudCpGitHubRepo {
	name: string;
	fullName: string;
	private: boolean;
	defaultBranch: string;
	cloneUrl: string;
}

export interface CloudCpGitHubReposResponse {
	repos: CloudCpGitHubRepo[];
}

// ---------------------------------------------------------------------------
// GitHub App connect flow (github_handlers.go)
//
// The secure, hosted GitHub connection: the control plane owns the GitHub App
// client id and secret, builds the install/authorize URL, catches the redirect
// on its own callback, and stores the installation. The desktop only opens the
// URL and polls for completion, then lists the App's repositories and creates a
// project from one. No GitHub secret ever reaches the desktop.
// ---------------------------------------------------------------------------

/** POST /orgs/{orgId}/github/installations/start */
export interface CloudCpStartGitHubInstallationResponse {
	installationUrl: string;
	expiresAt: string;
}

export interface CloudCpGitHubInstallation {
	id: string;
	githubInstallationId: string;
	accountLogin: string;
	accountType: string;
	status: string;
	repositorySelection: string;
	syncStatus: string;
	lastSyncedAt?: string;
	lastError?: string;
	createdAt: string;
	updatedAt: string;
}

/** GET /orgs/{orgId}/github/installations */
export interface CloudCpGitHubInstallationsResponse {
	installations: CloudCpGitHubInstallation[];
}

/** POST /orgs/{orgId}/github/installations/{installationId}/sync */
export interface CloudCpSyncGitHubInstallationResponse {
	installation: CloudCpGitHubInstallation;
}

/** One repository an installation grants access to (GET /orgs/{orgId}/github/repositories). */
export interface CloudCpGitHubAppRepository {
	githubRepositoryId: string;
	name: string;
	fullName: string;
	htmlUrl: string;
	defaultBranch: string;
	visibility: string;
	isPrivate: boolean;
	isArchived: boolean;
	access: string;
	grantedAt: string;
	revokedAt?: string;
}

export interface CloudCpGitHubRepositoriesPage {
	items: CloudCpGitHubAppRepository[];
	page: CloudCpPageInfo;
}

/** A billing plan's limits, from the plan's Stripe product metadata. */
export interface CloudCpPlanLimits {
	plan: string;
	maxActiveSandboxes: number;
	maxRunningSandboxes?: number;
	orchestratorSlots: number;
	windowHours: number;
	windowSessionHours: number;
	weeklySessionHours: number;
	manualResetsPerMonth: number;
}

/** Usage against the plan, in session-minutes of running sandbox time. */
export interface CloudCpBillingUsage {
	windowUsedMinutes: number;
	windowLimitMinutes: number;
	windowHours: number;
	windowResetsAt?: string;
	weeklyUsedMinutes: number;
	weeklyLimitMinutes: number;
	weeklyResetsAt?: string;
	manualResetsAllowed: number;
	manualResetsUsed: number;
	manualResetsRenewAt?: string;
	activeOrchestrators: number;
	activeWorkers: number;
	runningOrchestrators: number;
	runningWorkers: number;
}

/** GET /orgs/{orgId}/billing */
export interface CloudCpBillingSummary {
	/** Stripe is configured on this deployment. */
	enabled: boolean;
	exempt: boolean;
	/** How the org pays; absent on a control plane that predates it. */
	billingMode?: CloudCpBillingMode;
	plan: string;
	subscriptionStatus?: string;
	entitled: boolean;
	currentPeriodEnd?: string;
	/** When a plan set to cancel ends and the org moves to Free; absent while it renews. */
	cancelAt?: string;
	limits?: CloudCpPlanLimits;
	usage?: CloudCpBillingUsage;
	/** Plans available for checkout, cheapest first. */
	plans?: CloudCpPlanOffer[];
}

/** A plan the org can choose, priced from Stripe. Price fields are absent when Stripe could not be read. */
export interface CloudCpPlanOffer {
	name: string;
	id: string;
	unitAmount?: number;
	currency?: string;
	interval?: string;
	limits?: CloudCpPlanLimits;
}

// ---------------------------------------------------------------------------
// Shared sessions (`share_handlers.go`, `composer_handlers.go`, and the
// session.live frames of a live=1 event stream)
// ---------------------------------------------------------------------------

/** A person named by the composer lease. `name` is a display name, never an email. */
export interface CloudCpComposerParticipant {
	userId: string;
	name: string;
}

/**
 * The composer lease: a shared session's hard lock on talking to its agent.
 * Only the holder may send or steer.
 */
export interface CloudCpComposerLease {
	/** null while nobody holds the lease. */
	holder: CloudCpComposerParticipant | null;
	/** Increases with every grant; a holder presents it to send, steer, renew, or release. */
	epoch: number;
	/** Everyone waiting for the lease, first in line first. */
	waitlist: CloudCpComposerParticipant[];
	/** What the holder is typing, read-only for everyone else; null while they have typed nothing. */
	draft?: CloudCpComposerDraft | null;
}

/** The lease holder's draft; cursor is the caret's offset into text. */
export interface CloudCpComposerDraft {
	text: string;
	cursor: number;
}

/** Answer to every composer request; a refusal is this answer with `granted` false. */
export interface CloudCpComposerAnswer {
	composer: CloudCpComposerLease & {
		/** How long the caller's grant has left; 0 unless granted. */
		expiresInMs: number;
	};
	granted: boolean;
}

/** Someone with the session open right now. */
export interface CloudCpSessionViewer {
	userId: string;
	name: string;
	/** Profile photo from the sign-in provider, absent when unavailable. */
	avatarUrl?: string;
	/** member: an organization member; editor/viewer: a share grant's role. */
	role: "member" | "editor" | "viewer";
}

/** A session.live frame: the session's current live state, replacing the last one. */
export interface CloudCpSessionLive {
	type: "session.live";
	viewers: CloudCpSessionViewer[];
	composer: CloudCpComposerLease;
	/** Whether the person reading the stream may take the lease from its holder. */
	canTakeOver: boolean;
	/** The user the stream is authenticated as: the identity the server acts on. */
	you: string;
	/** What the session's turns run with, set by its owner. */
	chatSettings: CloudCpSessionChatSettings;
	/** Whether the person reading the stream owns the session and may change chatSettings. */
	canConfigure: boolean;
	/** Changes whenever a merge request in the project is asked for or decided. */
	mergeRequestsVersion?: string;
}

/** A session's owner-set turn settings; an absent field means the default. */
/** A person named by the control plane: their id and display name. */
export interface CloudCpPersonRef {
	userId: string;
	name: string;
}

export interface CloudCpSessionChatSettings {
	model?: string;
	reasoningEffort?: string;
	mode?: "read-only" | "standard" | "trusted";
	approvalMode?: "default" | "accept-edits" | "auto" | "bypass-permissions";
}
