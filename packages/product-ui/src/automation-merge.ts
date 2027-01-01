// Presentation only. Eligibility and filter decisions belong to the daemon.
export const mergeSource = "ao.pr.merged";
export const mergePermission = "automation.pr-merges.read";
export const mergeLabel = "AO · PR merged by AO";
export const mergeHint = "Only merges performed through AO qualify. Merges observed elsewhere and automation descendants are excluded.";
export const mergeFields: Record<string, string> = {
	targetBranch: "Target branch", repository: "Repository", prNumber: "PR number", title: "Title", action: "Action",
	stackLayer: "Stack layer", attribution: "Attribution", mergeCommit: "Merge commit", prLink: "PR link", automationOrigin: "Automation origin",
};

export function repositoryScope(value: string) {
	return typeof value === "string" && value.length <= 128 && /^[a-z0-9.-]+(:[0-9]+)?(\/[a-z0-9_.-]+){2,}$/.test(value)
		&& !value.split("/").some(part => part === "." || part === "..");
}

type Event = { fields?: Record<string, { text?: string | null; integer?: number | null }> | null };

export function mergeSample(event: Event) {
	const f = event.fields;
	const attribution = f?.attribution?.text;
	const label = attribution === "external" ? "Merged elsewhere" : attribution === "unknown" ? "Attribution uncertain" :
		f?.stackLayer?.integer ? "Stack layer" : "Merged by AO";
	return "PR #" + f?.prNumber?.integer + " · " + label;
}

export function mergeReason(event?: Event) {
	const f = event?.fields;
	if (f?.attribution?.text === "unknown") return "Merge attribution uncertain. No run started.";
	if (f?.attribution?.text === "external") return "AO observed this merge";
	return undefined;
}

export function mergeEvidence(stream: string, event?: Event) {
	const f = event?.fields;
	const repository = f?.repository?.text;
	const number = f?.prNumber?.integer;
	if (!repository || !repositoryScope(repository) || stream !== mergeSource + "@" + repository ||
		!number || !Number.isSafeInteger(number) || number < 1 || typeof f?.targetBranch?.text !== "string") return;
	const label = "PR #" + number + " · " + f.targetBranch.text;
	const commit = f.mergeCommit?.text;
	if (f.attribution?.text !== "ao" || typeof commit !== "string" || !/^[0-9a-f]{40}([0-9a-f]{24})?$/.test(commit))
		return { label, warning: mergeReason(event) ?? "Merge evidence unavailable." };
	const url = f.prLink?.text;
	const layer = f.stackLayer?.integer;
	return {
		label, number, commit, title: typeof f.title?.text === "string" ? f.title.text : undefined,
		detail: "Commit " + commit.slice(0, 7) + (Number.isSafeInteger(layer) ? " · Stack layer " + layer : ""),
		url: url === "https://" + repository + "/pull/" + number || url === "https://" + repository + "/-/merge_requests/" + number ? url : undefined,
	};
}

// An edited or retried run can refer to a different source from today's rule.
// Never turn JSON in the agent brief into a navigable link.
export function frozenMerge(brief: string | undefined, run: { id: string; automationId: string; revision?: number | null; source?: string | null }) {
	if (!brief || !["event", "retry"].includes(run.source ?? "")) return;
	try {
		const trigger = JSON.parse(brief)?.trigger;
		if (trigger?.runId !== run.id || trigger.automationId !== run.automationId || trigger.revision !== run.revision ||
			trigger.event?.source !== mergeSource) return;
		const found = mergeEvidence(mergeSource + "@" + trigger.event.scope, trigger.event);
		return found?.commit ? found.label + " · " + found.detail : undefined;
	} catch { return; }
}
