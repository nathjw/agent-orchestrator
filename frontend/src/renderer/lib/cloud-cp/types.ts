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

// ---------------------------------------------------------------------------
// Projects (`resource_handlers.go`)
// ---------------------------------------------------------------------------


export type CloudCpInterfaceMode = "tui" | "chat";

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

export interface CloudCpSessionResponse {
	session: CloudCpSession;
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
