import type { Health } from "./workflow-source";

export const linearSource = "linear.issue.label.added";
export const linearPermission = "automation.linear.read";
export const linearTitle = "Linear · Label added";
export const linearCadence = "Read only · The host checks about once a minute.";
export const linearFirstScan = "Each new or resumed automation sets its own baseline. It skips all label additions found in its first full scan.";
export const linearBaseline = linearFirstScan + " Existing labels don’t trigger runs. A recorded re-add counts as a new addition. Filters use issue values at observation.";
export const linearCoverage = "Grouped or delayed changes between checks may be missed. No guaranteed delivery or backfill.";
export const disconnected = "Linear unavailable. Ask the host owner to reconnect the workspace and verify read-only access.";
export const priorities = ["No priority", "Urgent", "High", "Medium", "Low"];
export const linearId = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const workspaceScope = /^[a-f0-9]{64}$/;
const issueKey = /^[A-Z0-9]{1,32}-[1-9][0-9]{0,18}$/;
export interface LinearDraft {
	linear?: string; scope: string; rules: { field: string; input: string; operator: string }[];
}
type Value = { text?: string | null; integer?: number | null };
type Event = { id: string; occurredAt: string; fields: Record<string, Value> | null };
type Trigger = { source?: string; scope?: string; permission?: string; match?: string; filters?: { field: string; operator: string; value: Value }[] };
type Catalog = {
	source: { id: string; scope: string; resource?: string; labelId?: string; permission?: string; discoverLinear?: boolean;
		coverage?: string; fields: { name: string; type: string; operators: string[] }[] };
	health: Health;
};

export function linearScope(scope: string) {
	const [root, label, extra] = scope.split(".");
	return extra === undefined && workspaceScope.test(root) && linearId.test(label);
}

export function linearEntry({ source: s, health }: Catalog) {
	return s.id === linearSource && s.permission === linearPermission && !!s.resource &&
		(linearId.test(s.resource) || s.discoverLinear && s.resource === "discover") &&
		(s.discoverLinear ? workspaceScope.test(s.scope) : linearScope(s.scope) && s.labelId === s.scope.split(".")[1]) &&
		Number.isSafeInteger(health.gaps) && health.gaps >= 0 &&
		["teamId", "statusId", "priority", "labelId"].every(name => s.fields.some(f => f.name === name &&
			f.type === (name === "priority" ? "integer" : "text") && Array.isArray(f.operators) && f.operators.includes("equals")));
}

// New subscriptions have only a workspace in the catalog. The host returns
// the exact child scope in label discovery, and resolves it again on preview.
export function selectedLinear<T extends Catalog>(entries: T[], scope: string): T | undefined {
	if (!linearScope(scope)) return;
	const [parent, labelId] = scope.split(".");
	const rows = entries.filter(linearEntry);
	const saved = rows.find(e => e.source.scope === scope);
	if (saved) return saved;
	const root = rows.find(e => e.source.scope === parent && e.source.resource !== "discover");
	if (root) return { ...root, source: { ...root.source, scope, labelId, discoverLinear: false } };
	return undefined;
}

export function knownLinear(t: Trigger) {
	const filters = t.filters ?? [];
	return t.permission === linearPermission && !!t.scope && linearScope(t.scope) && t.match === "all" &&
		Array.isArray(filters) && filters.length <= 3 && filters.every((p, i) => p?.operator === "equals" &&
			filters.findIndex(f => f.field === p.field) === i && p.value && Object.keys(p.value).length === 1 &&
			(p.field === "priority" ? Number.isInteger(p.value.integer) && !!priorities[p.value.integer!] :
				(p.field === "teamId" || p.field === "statusId") && typeof p.value.text === "string" && linearId.test(p.value.text)));
}

export function linearRule(t: Trigger) {
	if (!t.scope || !linearScope(t.scope) || t.filters !== undefined && !Array.isArray(t.filters)) return "Rule unavailable";
	const filters = t.filters?.map(rule => {
		if (!rule?.value) return "Unknown filter";
		const { field, operator, value } = rule;
		const name = field === "teamId" ? "Team" : field === "statusId" ? "Status" : field === "priority" ? "Priority" : field;
		const input = field === "priority" ? priorities[value.integer!] ?? value.integer : value.text;
		return name + (operator === "equals" ? " is " : " " + operator + " ") + input;
	}) ?? [];
	return ["Label added · " + t.scope.split(".")[1], filters.length && (t.match === "any" ? "Match any" : "Match all"), ...filters]
		.filter(Boolean).join(" · ");
}

// Poll timestamps belong to the shared source. They survive a subscription
// joining or resuming and cannot tell us when its own baseline is complete.
export function linearPollStatus(health: Health) {
	if (health.more) return "Checking more events";
	if (!health.succeededAt || health.gaps > 0 && !health.nextPollAt) return "Awaiting baseline";
	return "Last source poll succeeded";
}

export function linearGuidance(h: Health) {
	if (h.resyncRequired) return "Coverage lost. Polling paused. Review resync in Event sources. Missed additions won’t be replayed.";
	if (h.failure === "rate_limited") return "Linear rate limit reached. The host will retry automatically.";
	if (h.failure === "access_revoked" || h.failure === "credential_changed") return disconnected + " Review team and label access.";
	if (h.failure) return "Linear check failed. Verify workspace access on the host and refresh.";
	return undefined;
}

// Synthetic facts only. A retained label has no added labelId in history,
// so the daemon's required predicate rejects it. Never submit these as runs.
export function linearSamples(t: Trigger): Event[] {
	const rule = (field: string) => t.filters?.find(p => p.field === field)?.value;
	const priority = rule("priority")?.integer ?? 1;
	const teamId = rule("teamId") ?? { text: "22222222-2222-4222-8222-222222222222" };
	const statusId = rule("statusId") ?? { text: "33333333-3333-4333-8333-333333333333" };
	const sample = (i: number, key: number, value: number, retained = false) => {
		const issue = "11111111-1111-4111-8111-111111111" + key;
		return { id: issue + "/44444444-4444-4444-8444-44444444444" + i, occurredAt: "2026-01-01T00:0" + i + ":00Z",
			fields: { issueId: { text: issue }, issueKey: { text: "ENG-" + key }, teamId, statusId, priority: { integer: value },
				...(!retained && { labelId: { text: t.scope?.split(".")[1] } }) } };
	};
	const examples: Event[] = [sample(1, 324, priority), sample(2, 322, priority === 3 ? 1 : 3),
		sample(3, 319, priority, true), sample(4, 324, priority)];
	if (rule("statusId")) {
		const other = sample(5, 317, priority);
		other.fields.statusId = { text: statusId.text === "55555555-5555-4555-8555-555555555555" ?
			"66666666-6666-4666-8666-666666666666" : "55555555-5555-4555-8555-555555555555" };
		examples.push(other);
	}
	return examples;
}

export function linearExample(reason: string, event: Event, index: number) {
	const priority = priorities[event.fields?.priority.integer!];
	if (reason === "required" && !event.fields?.labelId) return "Label already present · No addition";
	if (reason === "filter") return index === 4 ? "Different status" : "Priority is " + priority;
	return reason === "matched" ? index === 3 ? "Re-added after removal" : "Label added" : reason;
}

export function linearEvidence(stream: string, event?: Event) {
	if (typeof stream !== "string") return;
	const [source, scope, extra] = stream.split("@");
	if (source !== linearSource || !scope || extra !== undefined || !linearScope(scope) || !event || typeof event.id !== "string") return;
	const fields = event.fields;
	const key = fields?.issueKey?.text;
	const [issue, change, tail] = event.id.split("/");
	if (!key || typeof key !== "string" || !issueKey.test(key) || tail !== undefined || !linearId.test(issue) || !linearId.test(change) ||
		issue !== fields?.issueId?.text || scope.split(".")[1] !== fields.labelId?.text ||
		typeof fields.teamId?.text !== "string" || !linearId.test(fields.teamId.text) ||
		typeof fields.statusId?.text !== "string" || !linearId.test(fields.statusId.text) ||
		!Number.isInteger(fields.priority?.integer) || !priorities[fields.priority.integer!] || !Number.isFinite(Date.parse(event.occurredAt))) return;
	return { key, issue, change, fields, scope, occurredAt: event.occurredAt };
}

// A second distinct history entry for the same issue and stream is
// evidence of another addition. Never infer a removal from poll timing.
export function linearReadds(rows: { stream: string; event?: Event; sequence: number }[]) {
	const first = new Map<string, { at: number; change: string }>();
	const additions = rows.flatMap(row => {
		const evidence = linearEvidence(row.stream, row.event);
		if (!evidence) return [];
		const key = row.stream + "/" + evidence.issue;
		const at = Date.parse(evidence.occurredAt);
		if (at < (first.get(key)?.at ?? Infinity)) first.set(key, { at, change: evidence.change });
		return [{ key, at, change: evidence.change, sequence: row.sequence }];
	});
	return new Set(additions.filter(a => a.at > first.get(a.key)!.at && a.change !== first.get(a.key)!.change).map(a => a.sequence));
}

export function frozenLinear(run: { source?: string; id: string; automationId: string; revision?: number | null }, brief?: string) {
	if (!brief || run.source !== "event" && run.source !== "retry") return;
	try {
		const t = JSON.parse(brief)?.trigger;
		if (t?.runId !== run.id || t.automationId !== run.automationId || !run.revision || t.revision !== run.revision) return;
		return linearEvidence(t.event?.source + "@" + t.event?.scope, t.event);
	} catch { return; }
}
