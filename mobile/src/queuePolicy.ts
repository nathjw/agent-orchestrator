import { approvalCopyFor, approvalOrder, type ApprovalMode } from "../../packages/product-ui/src/approval";
import type { PolicyChoice } from "./ApprovalPolicy";
import type { PairedClient, QueueBody } from "./client";
import { readLaunchModes } from "./launchPolicy";
import type { Item } from "./queue";
import { known, type FieldIssue } from "./workSettings";

type Settings = Item["settings"];
const isPolicy = (value: unknown): value is ApprovalMode => approvalOrder.some(m => m === value);
export const reviewerName = (index: number) => index ? "Supporting reviewer " + index : "Primary reviewer";

// Desktop's ProjectRolePermissions menu has a different order and vocabulary
// from live Chat. Keep the saved wire value separate from the checked row.
export function rolePolicy(harness: string, value?: string, reviewer = false) {
	const copy = approvalCopyFor(harness);
	const fixed = reviewer && harness === "claude-code";
	// The daemon starts default reviewers read-only, including Codex.
	const aliasDefault = harness === "codex" && !reviewer;
	const modes: ApprovalMode[] = ["auto", "accept-edits", "bypass-permissions"];
	if (!aliasDefault) modes.unshift("default");
	const choices: PolicyChoice[] = modes.map(mode => ({
		value: mode, mode, look: mode === "default" && reviewer ? "default" : undefined,
		label: mode === "default" ? reviewer ? "Read-only (default)" :
			harness === "claude-code" ? "Use Claude permissions" : copy.default.label :
			mode === "auto" ? "Auto" : mode === "accept-edits" ? "Accept edits" : copy[mode].label,
		description: mode === "default" && reviewer ? "Keeps this reviewer read-only" : copy[mode].description,
	}));
	const selected = value === "default" && aliasDefault ? "bypass-permissions" : value ?? (reviewer ? "default" : undefined);
	const label = choices.find(c => c.value === selected)?.label;
	const summary = !known(harness) ? "Unavailable agent" : value !== undefined && !isPolicy(value) ? "Unsupported policy" :
		fixed ? "Read-only · Fixed by Claude Code" :
		label || "Choose a policy";
	return { choices, selected, summary, fixed };
}

// New rows have no original slot, even when they replace a removed reviewer.
export type ReviewerSource = { original: number | null; policyFor?: string };

function policyRoles(settings: Settings, sources?: ReviewerSource[]) {
	return [
		{ key: "lead", name: "Lead", harness: settings.lead.agent ?? "", value: settings.lead.agentConfig?.permissions, reviewer: false },
		...(settings.taskAgents ?? []).map(a => ({ key: "preset:" + a.name, name: a.name, harness: a.harness, value: a.agentConfig?.permissions, reviewer: false })),
		...[settings.reviewer, ...settings.additionalReviewers ?? []].map((r, i) =>
			({ key: "reviewer:" + (sources ? sources[i]?.original : i), name: reviewerName(i),
				harness: r.harness, value: r.agentConfig?.permissions, reviewer: true })),
	];
}

type Role = ReturnType<typeof policyRoles>[number];
function issue(role: Role, reason: string): FieldIssue {
	return { section: role.reviewer ? "Reviewers" : "Agent", field: role.name + " approval policy",
		message: role.name + " · " + reason };
}

export function policyIssue(settings: Settings, fallback?: string) {
	for (const [index, role] of policyRoles(settings).entries()) {
		if (!role.harness && role.reviewer && role.value === undefined) continue;
		if (!known(role.harness) && (index || role.harness)) return issue(role, "Choose a supported agent or update the host.");
		if (role.reviewer && role.value === undefined) continue;
		if (!isPolicy(index === 0 && role.value === undefined ? fallback : role.value))
			return issue(role, "Choose a supported approval policy.");
	}
	return undefined;
}

export function checkedPolicies(settings: Settings): settings is QueueBody["settings"] {
	return !policyIssue(settings) && !!settings.lead.agent;
}

// Recheck changes and the executable team once per harness. An unchanged
// on-demand preset or disabled reviewer need not be installed to save work.
export async function checkOffers(api: PairedClient, settings: Settings, signal: AbortSignal, original?: Settings, draft = false,
	sources?: ReviewerSource[]) {
	const previous = new Map(original && policyRoles(original).map(role => [role.key, role]));
	const roles = policyRoles(settings, sources).flatMap((role, i) => {
		if (role.reviewer && (role.harness === "claude-code" || role.value === undefined)) return [];
		const prior = previous.get(role.key);
		const changed = !prior || prior.harness !== role.harness || prior.value !== role.value;
		if (!changed && (draft || (i !== 0 && !(role.reviewer && settings.autoReview)))) return [];
		return [{ ...role, changed }];
	});
	const offers = await Promise.all([...new Set(roles.map(r => r.harness))].map(h => readLaunchModes(api, h, signal)));
	for (const role of roles) {
		const offer = offers.find(o => o.harness === role.harness)!;
		if (offer.legacy) {
			if (role.changed) return issue(role, "Update this host to verify the new approval policy.");
			continue;
		}
		if (offer.error || offer.pending) return issue(role, offer.error || "Policies not confirmed. Refresh and try again.");
		if (!offer.modes.some(m => m === role.value))
			return issue(role, "Policy unavailable for this agent. Choose another approval policy.");
	}
	return undefined;
}
