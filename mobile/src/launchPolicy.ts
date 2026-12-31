import { useEffect, useState } from "react";
import { approvalCopyFor, approvalOrder, type ApprovalMode } from "../../packages/product-ui/src/approval";
import { HostError, type LaunchBody, type PairedClient } from "./client";
import { useLive } from "./discovery";
import { known } from "./workSettings";

export type ApprovalPick = { harness: string; mode: ApprovalMode };
type Offer = { harness: string; modes: ApprovalMode[]; guarded: boolean; legacy?: boolean; pending?: number; error?: string };
const mapped = (value: unknown): value is ApprovalMode => approvalOrder.some(mode => mode === value);
const maxAttempts = 10;
const checkingPolicy = (offer?: Offer) => !offer || !!offer.pending && offer.pending < maxAttempts;

export async function readLaunchModes(api: PairedClient, harness: string, signal: AbortSignal): Promise<Offer> {
	const empty = { harness, modes: [], guarded: false };
	if (!known(harness)) return { ...empty, error: "Choose an installed Chat agent." };
	try {
		const { body } = await api.read("listChatPermissionModes", { agents: harness }, signal);
		const rows = body.agents;
		if (Array.isArray(rows) && !rows.length) return { ...empty, pending: 1 };
		const row = rows?.[0];
		if (Array.isArray(rows) && rows.length === 1 && row?.agent === harness && Array.isArray(row.modes) &&
			row.modes.length && row.modes.every(mapped) && new Set(row.modes).size === row.modes.length)
			return { harness, modes: approvalOrder.filter(m => row.modes.includes(m)), guarded: body.launchApprovalCheck === true };
	} catch (error) {
		if (signal.aborted) throw error;
		if (error instanceof HostError && !error.failure && error.unsupported) return { ...empty, legacy: true };
		if (error instanceof HostError && [401, 403].includes(error.status))
			return { ...empty, error: "Access denied. Check this pairing." };
	}
	return { ...empty, error: "Couldn’t confirm approval policies. Refresh settings." };
}

// A readiness omission is not a fixed policy. Retry it on Desktop's cadence,
// without tying the editor, draft or other settings reads to that timer.
export function useLaunchModes(client: PairedClient | undefined, project: string, harness: string, account?: string, model?: string) {
	// A failed preflight invalidates the previous choice immediately. Passive
	// refreshes keep the current offer and its bounded retry count.
	const [revision, invalidate] = useState(0);
	const key = JSON.stringify([harness, account, model, revision]);
	const query = useLive(harness ? client : undefined, project, key, async (api, signal, previous?: Offer) => {
		const offer = await readLaunchModes(api, harness, signal);
		if (offer.pending) offer.pending += previous?.pending ?? 0;
		return offer;
	}, { watch: false });
	const offer = query.verified ? query.value : undefined;
	useEffect(() => {
		if (!offer?.pending || offer.pending >= maxAttempts) return;
		const timer = setTimeout(query.refreshIfIdle, 3000);
		return () => clearTimeout(timer);
	}, [offer]);
	return { offer, checking: checkingPolicy(offer), refresh: () => invalidate(n => n + 1), refreshIfIdle: query.refreshIfIdle };
}

export function launchPolicy(harness: string, pick: ApprovalPick | undefined, offer?: Offer, projectDefault?: string) {
	if (offer?.harness !== harness) offer = undefined;
	const project = projectDefault !== undefined;
	const source = project ? "Project default" : "Agent default";
	const copy = approvalCopyFor(harness);
	const modes = offer?.modes ?? [];
	const only = modes.length === 1 ? modes[0] : undefined;
	// Desktop corrects native-only agents explicitly. Codex default is a grant,
	// so never synthesize that override, even for a one-entry catalog.
	const native = only === "default" && harness !== "codex";
	const inherited = native ? "default" : projectDefault || "auto";
	const explicit = pick?.harness === harness && mapped(pick.mode) && modes.includes(pick.mode) ? pick.mode : undefined;
	const canInherit = mapped(inherited) && (offer?.legacy || modes.includes(inherited)) &&
		only !== "bypass-permissions" && !(only === "default" && !native);
	const defaultMode = canInherit ? inherited : undefined;
	const effective = pick ? explicit : defaultMode;
	const label = pick && mapped(pick.mode) ? approvalCopyFor(pick.harness)[pick.mode].label : "";
	const defaultLabel = native ? copy.default.label : source + (mapped(inherited) ? " · " + copy[inherited].label : "");
	const checking = checkingPolicy(offer);
	let issue = "";
	if (!checking) {
		if (offer?.pending) issue = "Approval policy still unconfirmed. Refresh settings.";
		else if (offer?.error) issue = offer.error;
		else if (pick && !explicit) issue = (label || "Saved approval policy") + " is unavailable. Choose an approval policy in Settings.";
		else if (!effective) issue = only === "bypass-permissions" ?
			"This agent only offers Bypass permissions. Review it in Settings or choose another agent." :
			"Choose an available approval policy in Settings.";
	}
	const summary = effective ? label || defaultLabel : label ? label + " · Unconfirmed" : issue || "Unconfirmed";
	const fields: Pick<LaunchBody, "approvalMode" | "expectedApprovalMode"> = {};
	if (effective && (pick || native)) fields.approvalMode = effective;
	if (effective && offer?.guarded) fields.expectedApprovalMode = effective;
	const identity = JSON.stringify([harness, pick ? "override" : native ? "native" : project ? "project" : "agent",
		effective, offer?.legacy, offer?.guarded]);
	return { harness, modes, pick, copy, native, inherited: defaultMode, defaultLabel, legacy: offer?.legacy,
		summary, checking, issue, effective, fields, identity };
}

export type LaunchPolicy = ReturnType<typeof launchPolicy>;

// Intersect the paired Chat offer with R01. Fail closed if a stale host
// advertises an interactive policy (including Codex auto) as unattended.
export function scheduledPolicy(harness: string, saved: string, allowed: string[], offer?: Offer): LaunchPolicy {
	const modes = offer?.guarded ? offer.modes.filter(mode => allowed.includes(mode) && (
		harness === "codex" && mode === "default" ||
		harness === "deepseek-harness" && (mode === "auto" || mode === "bypass-permissions") ||
		harness === "claude-code" && mode === "bypass-permissions"
	)) : [];
	const pick = mapped(saved) ? { harness, mode: saved } : undefined;
	const policy = launchPolicy(harness, pick, offer && { ...offer, modes });
	const effective = pick && policy.effective;
	const checking = !!allowed.length && policy.checking;
	const issue = checking ? "" : offer?.error || (allowed.length && offer?.pending ? policy.issue :
		!policy.modes.length ? "No policy can run unattended. Choose another agent or account." :
		!saved ? "Choose an approval policy for future runs." :
		!effective ? "The saved policy is unavailable. Choose another approval policy." : "");
	return { ...policy, inherited: undefined, native: false, legacy: false, effective, issue, checking, fields: effective ? policy.fields : {},
		summary: effective ? policy.copy[effective].label : checking ? "Checking policies…" :
			policy.modes.length ? "Choose a policy" : "None available" };
}
