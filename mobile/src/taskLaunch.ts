import { effectiveWorkflow } from "../../packages/product-ui/src/workflow-default";
import { HostError, type GroupCost, type LaunchBody, type PairedClient, type QueueBody, type Session } from "./client";
import { launchPolicy, readLaunchModes, type LaunchPolicy } from "./launchPolicy";
import { valid } from "./discovery";
import { panelReviewer, verifyReviewerChoices } from "./reviewerSettings";
import { local, validateSelection, type Address } from "./files";
import { known, launchAutomation, taskMemories, previewIssues, selection, workIssue, workOptions, type Brief, type FieldIssue, type Preview, type WorkOptions } from "./workSettings";

export interface LaunchReview {
	options: WorkOptions;
	policy?: LaunchPolicy;
	preview?: Preview;
	groupCost?: GroupCost;
	issues: string[];
	fieldIssue?: FieldIssue;
	identity: string;
}

export function problem(error: unknown, policy?: string) {
	if (error instanceof HostError) {
		if (["INVALID_REVIEW_SETTINGS", "REVIEWER_UNAVAILABLE"].includes(error.body?.code ?? ""))
			return "Check the reviewers and their sign-in under Settings → Review.";
		if (["CHAT_PERMISSION_MODE_UNSUPPORTED", "INVALID_APPROVAL_MODE"].includes(error.body?.code ?? ""))
			return (policy || "Approval policy") + " is unavailable. Check the agent and model in Settings before trying again.";
		if (error.unsupported || error.status === 404) return "Update AO on the host to support task launches, then reconnect.";
		if (error.failure === "LIMIT" || error.status === 413) return "The selection is too large. Reduce the files or brief, or use Desktop.";
		if (error.body?.code === "CLIENT_REQUEST_INCOMPLETE") return "The original launch is incomplete. Check the receipt again or inspect Tasks on the host before setting it aside.";
		if (error.body?.code === "CLIENT_REQUEST_CONFLICT") return "That request already belongs to another task. Check Tasks on Desktop.";
		if (/^MEMOR(Y_|IES_)/.test(error.body?.code ?? "") || error.body?.code === "INVALID_MEMORY_CHOICE")
			return "Couldn’t use AO memories. Check the host settings or turn off Use memories and review again.";
		if (error.body?.code === "TASK_GROUP_BUDGET") return "Check the group cost limit and release any stop on Desktop.";
		if (error.body?.code === "WORKFLOW_PANEL_CHANGED") return "Refresh the review panel and GitHub publisher. Check sign-in on the host.";
		if (/ACCOUNT|AUTH|PUBLISHER/.test(error.body?.code ?? "")) return "Restore the provider sign-in on the host in Desktop → Host settings → Harnesses. Check GitHub sign-in for combined reviews.";
		if (error.failure === "STALE" || error.status === 409) return "The host or launch settings changed. Refresh and review again.";
		if (error.status === 403) return "Access denied. Check this pairing on the host.";
		if (error.status === 400) return "The host rejected this launch. Check the agent, files and workflow settings.";
	}
	if (error instanceof Error && error.message === "STALE") return "File access expired. Remove the files and select them again.";
	return "Couldn’t confirm the host response. Reconnect and check again.";
}

export function reviewSettings(s: Brief["settings"], options: WorkOptions, queued = false) {
	const { account, model, workflow, group, effort } = selection(s, options);
	const { memories, ...defaults } = options.defaults;
	const automation = !queued && s.taskType === "implementation" && launchAutomation(s, options);
	return JSON.stringify([defaults, automation, s.useMemories === true && memories, s.useMemories, account?.id, account?.email,
		account?.orgId, account?.signedIn, account?.device, account?.loggedIn,
		model?.id, model?.defaultEffort, effort, group, workflow?.ref, workflow?.revision, workflow?.requirements, workflow?.family?.archived, workflow?.reviewPanel]);
}

function launchReviewers(s: Brief["settings"], options: WorkOptions) {
	return launchAutomation(s, options).autoReview && selection(s, options).workflow?.reviewPanel ?
		s.reviewers?.map(panelReviewer) : s.reviewers;
}

export async function reviewLaunch(api: PairedClient, address: Address, brief: Brief, signal: AbortSignal, queue?: Pick<QueueBody, "draft" | "settings"> & { inheritedPolicy?: boolean }): Promise<LaunchReview> {
	const { settings: s, files, prompt } = brief;
	const projectId = address.scope.project;
	if (api.scope.handle !== address.handle || (queue ? address.scope.kind !== "queue" : address.scope.kind !== "launch" || !files.every(local)))
		throw new HostError("getTaskLaunch", 409);
	await validateSelection(address, files);
	const [{ body: projects }, options] = await Promise.all([
		api.read("listProjects", {}, signal), workOptions(api, projectId, s.worker, signal),
	]);
	if (!projects.projects.some(p => p.id === projectId && !p.archivedAt && !p.folderMissing))
		return { options, issues: ["Restore the project and its folder on the host before starting."], identity: "" };
	const { defaults } = options;
	if (queue) {
		const q = queue.settings;
		if (q.lead.agent !== defaults.worker || queue.inheritedPolicy && q.lead.agentConfig.permissions !== defaults.config.permissions)
			throw new HostError("getTaskLaunch", 409);
		defaults.config = q.lead.agentConfig ?? {};
		defaults.autoReview = q.autoReview;
		defaults.reviewers = [q.reviewer, ...q.additionalReviewers ?? []];
	}
	const { worker } = defaults;
	const { workflow, account } = selection(s, options);
	const invalid = workIssue(brief, options, queue ? queue.draft ? "draft" : "queue" : "direct");
	if (invalid) return { options, issues: [invalid.message], fieldIssue: invalid, identity: "" };
	const direct = !queue && s.taskType === "implementation" ? launchAutomation(s, options) : undefined;
	const active = direct ? direct.autoReview : s.taskType === "implementation" && defaults.autoReview;
	const explicit = direct && launchReviewers(s, options);
	const reviewers = explicit ?? defaults.reviewers;
	if (explicit) {
		const issue = await verifyReviewerChoices(api, projectId, explicit, defaults.reviewers, signal);
		if (issue) return { options, issues: [issue], identity: "",
			fieldIssue: { section: "Reviewers", field: "Review", message: issue } };
	}
	const preview = workflow ? (await api.read("previewWorkflow", {
		projectId, workflowRef: workflow.ref, worker, taskType: s.taskType, fileCount: files.length, promptProvided: !!prompt.trim(),
		direct: direct?.choiceKey ? { autoReview: direct.autoReview, autoMerge: direct.autoMerge, reviewers: explicit } : undefined,
		queue: queue && { draft: queue.draft, autoReview: defaults.autoReview, autoMerge: !!queue.settings.autoMerge,
			reviewers: [queue.settings.reviewer, ...queue.settings.additionalReviewers ?? []] },
	}, signal)).body : undefined;
	const issues = previewIssues(preview, queue?.draft);
	if (workflow && !queue?.draft && !preview?.readerKey)
		issues.push("Cannot verify workflow readers. Check their accounts or update AO on the host and retry.");
	if (workflow && (!preview?.definition?.published || preview.definition.ref !== workflow.ref ||
		preview.definition.revision !== workflow.revision || preview.definition.taskType !== s.taskType || !preview.digest))
		issues.push("The host could not verify this exact version. Refresh published workflows.");
	const panelMissing = active && workflow?.reviewPanel && !preview?.panel?.active;
	if (preview?.panel && preview.panel.active !== active || active && !reviewers.length || panelMissing)
		issues.push("The review policy changed. Check the reviewers again.");
	if (queue?.draft) return { options, preview, issues, identity: "" };
	// Queue presets are available to the lead on demand. Only check the launch team.
	const ids = [...new Set([worker, ...(active ? reviewers.map(r => r.harness) : [])])];
	if (!ids.every(known)) return { options, preview, issues: ["Check the saved agent and reviewer choices on Desktop."], identity: "" };
	const [{ body }, costs] = await Promise.all([
		api.read("ensureAgentReadiness", { agentIds: ids }, signal),
		s.group ? api.read("listTaskGroupCosts", { projectId }, signal) : undefined,
	]);
	if (costs && costs.body.projectId !== projectId) throw new HostError("listTaskGroupCosts");
	const groupCost = costs?.body.groups.find(g => g.groupId === s.group);
	if (groupCost?.reached || groupCost?.resumeRequired || !queue && s.group && (!groupCost || groupCost.pendingStops))
		issues.push("Check the group cost limit and release any stop on Desktop.");
	options.agents = body.agents;
	const readiness = ids.map(id => {
		const a = body.agents.find(row => row.id === id);
		const selectedLogin = id === worker && account?.signedIn && !account.device &&
			!(active && reviewers.some(r => r.harness === id));
		if (a?.installation.state !== "installed") issues.push("Install or check " + id + " in Desktop → Host settings → Harnesses.");
		else if (!selectedLogin && a.effectiveReadiness !== "ready" && a.authentication.state !== "configured")
			issues.push(id === "codex" ? "Sign in to Codex under Settings → Codex sign-in." :
				"Verify sign-in for " + id + " in Desktop → Host settings → Harnesses.");
		return [id, a?.effectiveReadiness, a?.authentication.state, a?.authentication.account?.email, a?.authentication.account?.organization];
	});
	const policy = queue ? undefined : launchPolicy(worker, s.approval, await readLaunchModes(api, worker, signal), defaults.config.permissions ?? "");
	if (policy && (policy.issue || !policy.effective)) {
		const message = policy.issue || "Couldn’t confirm approval policy. Review the task again.";
		return { options, preview, groupCost, policy, issues: [...issues, message], identity: "",
			fieldIssue: { section: "Agent", field: "Approval policy", message } };
	}
	// Only stable facts belong in this comparison. A new publication elsewhere,
	// usage timestamps and other agents' activity do not change a pinned launch.
	const identity = JSON.stringify([api.scope, address.scope, brief, queue, reviewSettings(s, options, !!queue), readiness,
		groupCost?.maxCostUsd, groupCost?.revision, preview?.digest, preview?.readerKey, preview?.readers, preview?.panel, preview?.workflowPublisher, issues, ...(policy ? [policy.identity] : [])]);
	return { options, preview, groupCost, policy, issues, identity };
}

export function launchBody(brief: Brief, review: LaunchReview, consent: string, legacyRetry = false): Omit<LaunchBody, "clientRequestId"> {
	const { settings: s, prompt, title } = brief;
	const { options, preview, identity } = review;
	const { worker, key } = options.defaults;
	const automation = launchAutomation(s, options);
	// A pre-automation attempt must reproduce the original body byte for byte.
	const choiceKey = legacyRetry ? undefined : automation.choiceKey;
	if (!choiceKey && s.taskType === "implementation" && (s.autoReview !== undefined || automation.autoMerge || s.reviewers))
		throw new HostError("spawnSession", 409);
	const { group, account } = selection(s, options);
	const useMemories = s.useMemories === true;
	const expectedMemoryKey = useMemories ? taskMemories(options).key : undefined;
	if (useMemories && !expectedMemoryKey) throw new HostError("spawnSession", 409);
	if (!review.policy?.effective || review.policy.harness !== worker || !known(worker) || review.issues.length || !identity || (preview?.panel?.active && consent !== identity))
		throw new HostError("spawnSession", 409);
	return {
		...review.policy.fields,
		prompt, taskType: s.taskType, expectedLaunchKey: choiceKey ?? key, harness: worker, useMemories, expectedMemoryKey,
		...(choiceKey && { autoReview: s.autoReview, autoMerge: automation.autoMerge, reviewers: launchReviewers(s, options) }),
		displayName: title.trim() || undefined, requestedOutput: s.output || undefined,
		model: s.model || undefined, effort: s.effort || undefined,
		// Explicit account picks require a subscription. A CLI device login
		// goes through the host’s default binding with its reviewed ID pinned.
		...(account && (!s.account && !account.signedIn ? { expectedDefaultAccountId: account.id } : { accountId: account.id })),
		maxCostUsd: s.budget ? Number(s.budget) : undefined,
		taskGroup: group ? { group: { id: group.id, revision: group.revision } } : undefined,
		workflowRef: effectiveWorkflow(s) || undefined, workflowReaderKey: preview?.readerKey,
		...(preview?.panel?.active && { workflowPanelKey: preview.panel.key, workflowPublisher: preview.workflowPublisher }),
	};
}

function projectWorker(row: Session, project: string) {
	return valid(row) && row.projectId === project && row.kind === "worker" && !row.taskParentId;
}

export function checkTask(row: Session, project: string) {
	if (!projectWorker(row, project) || row.mode !== "chat") throw new HostError("spawnSession");
	return row;
}

export async function receipt(api: PairedClient, projectId: string, clientRequestId: string, signal: AbortSignal) {
	const { body } = await api.read("getTaskReceipt", { projectId, clientRequestId }, signal);
	if (body.clientRequestId !== clientRequestId || body.projectId !== projectId || typeof body.sessionId !== "string")
		throw new HostError("getTaskReceipt");
	if (!body.sessionId) return undefined;
	const { body: { session } } = await api.read("getSession", { sessionId: body.sessionId }, signal);
	// Desktop may have switched the committed worker to Terminal while offline.
	if (session?.id !== body.sessionId || !projectWorker(session, projectId)) throw new HostError("getTaskReceipt");
	return session;
}

export function needsReceipt(cause: unknown) {
	// Native decoding can fail after the host committed a successful response.
	if (!(cause instanceof HostError) || cause.failure === "INCOMPATIBLE") return true;
	if (cause.unsupported || cause.failure === "STALE" || cause.failure === "CANCELLED") return false;
	return !cause.status || cause.status >= 500 || cause.status === 408 ||
		/CLIENT_REQUEST|SPAWN_TIMEOUT|SPAWN_CANCELLED/.test(cause.body?.code ?? "");
}
