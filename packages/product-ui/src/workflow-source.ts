export const workflowSource = "github.workflow.completed";
export const workflowPermission = "automation.github-actions.read";
export const workflowTitle = "GitHub · Workflow completed";
export const workflowFields = ["conclusion", "branch", "event"];
export const conclusions = ["failure", "success", "cancelled", "timed_out", "action_required", "neutral", "skipped", "stale", "startup_failure"];
export const noConnection = "No verified GitHub connection. Ask the host owner to configure read-only Actions and Metadata access.";
export const baseline = "The host checks for completed attempts about once a minute. Existing runs are ignored when you enable this trigger.";
export const resyncWarning = "The host will start a new baseline for every automation using this workflow. Missed events will not be replayed.";
export const repositoryScope = /^[a-f0-9]{64}$/;
export const workflowScope = /^([a-f0-9]{64})\.([1-9]\d{0,18})$/;
const decimal = /^[1-9]\d{0,18}$/;
const repositoryName = /^[a-zA-Z0-9-]+\/[a-zA-Z0-9_.-]+$/;

export interface Health {
	failure?: string; resyncRequired?: boolean; succeededAt?: string | null; nextPollAt?: string | null;
	checkedAt?: string | null; gaps: number; more: boolean;
}
type Fields = Record<string, { text?: string | null; integer?: number | null; boolean?: boolean | null }>;
interface Sample { id: string; fields: Fields | null }
interface Catalog {
	source: { id: string; scope: string; permission?: string; resource?: string; workflowId?: string;
		discoverWorkflows?: boolean; examples?: Sample[] };
	health: Health;
}

export function workflowEntry({ source: s, health }: Catalog) {
	return s.id === workflowSource && s.permission === workflowPermission && !!s.resource && repositoryName.test(s.resource) &&
		(s.discoverWorkflows ? repositoryScope.test(s.scope) : !!s.workflowId && workflowScope.exec(s.scope)?.[2] === s.workflowId) &&
		!!health && Number.isSafeInteger(health.gaps) && health.gaps >= 0;
}

// Only subscribed workflows are catalogued. Resolve new and paused
// workflows from their repository and let the host evaluate the examples.
export function selectedWorkflow<T extends Catalog>(entries: T[], scope: string): T | undefined {
	const match = workflowScope.exec(scope);
	if (!match) return;
	const [, parent, workflowId] = match;
	const saved = entries.find(e => e.source.id === workflowSource && e.source.scope === scope && e.source.workflowId === workflowId);
	if (saved) return saved;
	const root = entries.find(e => e.source.id === workflowSource && e.source.discoverWorkflows && e.source.scope === parent);
	if (!root) return;
	const examples = root.source.examples?.map(sample => ({
		...sample, fields: { ...sample.fields, workflowId: { text: workflowId } },
	}));
	return { ...root, source: { ...root.source, discoverWorkflows: false, workflowId, scope, examples } };
}

export function healthLabel(h: Health, source = workflowSource) {
	if (h.resyncRequired) return "Coverage gap";
	if (h.failure === "rate_limited") return "Rate limited";
	if (h.failure === "access_revoked") return "Reconnect GitHub";
	if (h.failure) return "Check failed";
	// Resync clears the poll schedule but preserves the pre-gap success.
	if ((source === workflowSource || openingFor(source)) && h.gaps > 0 && !h.nextPollAt) return "Awaiting a successful check";
	return h.more ? "Checking more events" : h.succeededAt ? "Healthy" : "Awaiting a successful check";
}

export function guidance(h: Health, source?: string) {
	if (h.resyncRequired) return "Coverage was lost. The host paused this source. Events since the last successful check may be missing.";
	if (h.failure === "rate_limited") return "Waiting for GitHub’s rate limit to reset. The host will retry automatically.";
	if (openingFor(source) && h.failure) return "Check read access to this repository and its " + (source === issueOpened ? "issues" : "pull requests") + " on the host.";
	if (h.failure === "access_revoked") return "Ask the host owner to reconnect GitHub and restore read-only access to this repository and workflow.";
	if (h.failure === "credential_changed") return "The GitHub connection changed. Check access again.";
	if (h.failure) return "Check repository visibility and Actions access on the host, then try again.";
	return undefined;
}

export function workflowFacts(sample?: Sample) {
	const f = sample?.fields;
	return [f?.conclusion?.text, f?.branch?.text, f?.event?.text].filter(v => typeof v === "string").join(" · ");
}

export function attemptTitle(sample?: Sample) {
	const f = sample?.fields;
	const id = f?.runId?.text;
	const n = f?.attempt?.integer;
	if (typeof id === "string" && decimal.test(id) && n && Number.isSafeInteger(n) && n > 0 && sample?.id === id + "/" + n)
		return "Run " + id + " · Attempt " + n;
	return undefined;
}

// Keep this a selectable reference. Never navigate the WebView or turn
// arbitrary provider text into a link, including in a frozen brief.
export function attemptReference(sample?: Sample) {
	const f = sample?.fields;
	const link = f?.runLink?.text;
	if (!attemptTitle(sample) || typeof link !== "string") return;
	const repo = link.split("/").slice(3, 5).join("/");
	if (!repositoryName.test(repo) || /^\.{1,2}$/.test(repo.split("/")[1])) return;
	if (link === "https://github.com/" + repo + "/actions/runs/" + f?.runId.text + "/attempts/" + f?.attempt.integer) return link;
	return undefined;
}

export function frozenAttempt(run: { source?: string; id: string; automationId: string; revision?: number | null }, brief?: string) {
	if (!brief || run.source !== "event" && run.source !== "retry") return;
	try {
		const t = JSON.parse(brief)?.trigger;
		const e = t?.event;
		if (t?.runId !== run.id || t.automationId !== run.automationId || !run.revision || t.revision !== run.revision ||
			typeof e?.scope !== "string") return;
		if (openingFor(e.source) && repositoryScope.test(e.scope) && openingReference(e) &&
			e.fields.kind.text === (e.source === issueOpened ? "issue" : "pull_request")) {
			return [openingTitle(e), openingFacts(e), openingReference(e)].filter(Boolean).join("\n");
		}
		if (e.source !== workflowSource || !workflowScope.test(e.scope) ||
			e.fields?.workflowId?.text !== e.scope.split(".")[1] || !attemptTitle(e)) return;
		return [attemptTitle(e), workflowFacts(e), typeof e.fields.headSha?.text === "string" && "Commit " + e.fields.headSha.text,
			attemptReference(e)].filter(Boolean).join("\n");
	} catch { return; }
}

export interface WorkflowSelection { opening?: Opening["source"]; connection: string; repository: string; repositoryId?: string }
export function savedWorkflow(scope: string, opening?: Opening["source"]) {
	const repository = scope.split(".")[0];
	return { connection: repository, repository, opening };
}

export const issueOpened = "github.issue.opened";
export const pullOpened = "github.pull_request.opened";
export const openings = [
	{ source: issueOpened, permission: "automation.github-issues.read", title: "GitHub · Issue opened", fields: ["label", "authorType"] },
	{ source: pullOpened, permission: "automation.github-pulls.read", title: "GitHub · PR opened", fields: ["baseBranch", "draft", "authorType"] },
] as const;
export type Opening = typeof openings[number];
export const openingFor = (id?: string) => openings.find(kind => kind.source === id);
export const openingLabels: Record<string, string> = { label: "Label", baseBranch: "Base branch", draft: "State", authorType: "Author category" };
export const openingHint = "Filters use values at the first check. Existing items, edits, label changes, reopens and merges don’t trigger runs.";
export const openingValues = (field: string): [string, string][] | undefined =>
	field === "draft" ? [["false", "Ready"], ["true", "Draft"]] :
	field === "authorType" ? ["User", "Bot", "Organization", "Mannequin"].map(type => [type, type]) : undefined;
export const openingValue = (field: string, input: string) => openingValues(field)?.find(([value]) => value === input)?.[1] ?? input;

export function openingEntry({ source, health }: Catalog) {
	const kind = openingFor(source.id);
	return !!kind && source.permission === kind.permission && !!source.resource && repositoryName.test(source.resource) &&
		repositoryScope.test(source.scope) && !source.workflowId && !source.discoverWorkflows &&
		!!health && Number.isSafeInteger(health.gaps) && health.gaps >= 0;
}

// Resolve names only from the caller’s host catalog. A saved scope can
// outlive its connection, or refer to another grant for the same repo.
export function openingRepository(source: string, scope?: string, entries: Catalog[] = []) {
	if (!scope) return "Choose repository";
	const name = entries.find(e => e.source.id === source && e.source.scope === scope && openingEntry(e))?.source.resource;
	if (!name) return "Scope " + scope;
	const ambiguous = entries.some(e => e.source.id === source && e.source.scope !== scope && e.source.resource === name);
	return ambiguous ? name + " · " + scope : name;
}

export function openingTitle(event?: Sample) {
	const f = event?.fields;
	const n = f?.number?.integer;
	if (!n || !Number.isSafeInteger(n) || n < 1) return;
	const kind = f?.kind?.text;
	if (kind !== "issue" && kind !== "pull_request") return;
	const detail = f?.baseBranch?.text || f?.label?.text;
	return (kind === "issue" ? "Issue #" : "PR #") + n + (typeof detail === "string" && detail ? " · " + detail.replaceAll("\n", ", ") : "");
}

export function openingFacts(event?: Sample) {
	const f = event?.fields;
	if (!openingTitle(event)) return;
	const draft = f?.draft?.boolean;
	return [typeof draft === "boolean" && (draft ? "Draft" : "Ready"), typeof f?.authorType?.text === "string" && f.authorType.text].filter(Boolean).join(" · ");
}

export function openingReason(reason: string, event?: Sample) {
	if (reason !== "required" || !openingTitle(event)) return;
	if (event?.fields?.action?.text === "edited") return "Existing item edited";
	return event?.fields?.kind?.text === "pull_request" ? "Pull request" : "Issue";
}

export function openingReference(event?: Sample) {
	const f = event?.fields;
	const link = f?.link?.text;
	if (!openingTitle(event) || !event || !/^[1-9]\d{0,18}\/opened$/.test(event.id) || typeof link !== "string" || f?.action?.text !== "opened") return;
	const repo = link.split("/").slice(3, 5).join("/");
	if (!repositoryName.test(repo) || /^\.{1,2}$/.test(repo.split("/")[1])) return;
	const path = f.kind.text === "issue" ? "issues" : "pull";
	if (link === "https://github.com/" + repo + "/" + path + "/" + f.number.integer) return link;
	return undefined;
}
