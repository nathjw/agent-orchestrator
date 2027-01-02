import { linearFirstScan, linearSource } from "../../packages/product-ui/src/linear-source";
import { useLinearPicker } from "../../packages/product-ui/src/LinearPicker";
import { useWorkflowPicker } from "../../packages/product-ui/src/WorkflowPicker";
import { openingFor, workflowSource } from "../../packages/product-ui/src/workflow-source";
import { conversationChanges, conversationError, conversationIssue, conversationLabel, conversationPolicy, conversationProblem } from "../../packages/product-ui/src/schedule-conversation";
import { recheckGrant, useDraftAccess } from "./AutomationDrafts";
import { downstream, pendingHelp, pendingEffect, pickupWarning, planningSettings, pendingDestination, pendingLimits, revokePending, pendingSupported, sameGrant, draftPermission, grantFields, matchesGrantReceipt, pausedLane } from "../../packages/product-ui/src/schedule-drafts";
import { eventName, buildTrigger, eventDraft, triggerGuard, sourceFor, eventSources, supportedTrigger, timer, triggerLabel } from "./automationEvents";
import { pauseEffects, resumeEffects } from "../../packages/product-ui/src/automation-control";
import { useEffect, useEffectEvent, useLayoutEffect, useRef, useState } from "react";
import { ArrowRight, CirclePause, Play, FileText, Trash2 } from "lucide-react";
import { fileIssue, supportsFile, unsupportedFile } from "../../packages/product-ui/src/schedule-file";
import { editedDraftAccess, projectChoices, reviewSave, scheduleReview, workspaceFields, workspaceIssue } from "../../packages/product-ui/src/schedule-workspace";
import { HeaderOptions } from "./Header";
import { BriefEditor, type SettingSection } from "./BriefEditor";
import { AgentBrief, Checkouts, scheduleSections, timingLabel } from "./ScheduleSettings";
import { Confirmation, Sheet } from "./Surface";
import { DraftField, useDraft, useSaveDrafts, useView } from "./Workspace";
import { effortLabel } from "./ModelEffort";
import { SettingSwitch } from "./SettingSwitch";
import { LaunchFacts, policyLabel } from "./AutomationVersions";
import { useScheduledAgent, type DraftReview, type ScheduledAgent } from "./scheduledAgent";
import { WorkTitle } from "./WorkFields";
import { join } from "./WorkFacts";
import { HostError, type Automation, type AutomationPreview, type PairedClient, type PreviewFields } from "./client";
import { useLive, useWriteState } from "./discovery";
import { activeEvent, capabilities, changes, checkReceipt, editable, initialDraft, modes, previewSchedule, selectionOf,
	onlyRevoking, rebaseSchedule, restoreGrant, unknownPendingGrant, ruleText, scheduleIssue, writingIssue, type ScheduleDraft } from "./schedule";
import { bridgeIdentifier, scheduleClock, useConversationSource, type Schedule } from "./automationModel";
import { classify } from "./writes";

export function useAuthoring(client?: PairedClient, target?: Schedule, eventDetail = false) {
	const scope = { project: "", form: "automation/chat", instance: target?.automationId, version: target?.createdAt };
	const catalog = useLive(client, target?.projectId ?? "", "automation-capabilities",
		(api, signal) => capabilities(api, signal, target && bridgeIdentifier(target.projectId) ? target.projectId : undefined), { projectEventsOnly: true });
	const [draft, store] = useView<ScheduleDraft | undefined>(scope, "settings", undefined);
	const [open, show] = useView(scope, "writing", false);
	const [title, rename] = useView(scope, "title", "");
	const [prompt, write] = useDraft(scope);
	const sources = useLive(open || eventDetail && (target || catalog.verified) ? client : undefined, "", open ? "edit-sources" : "event-sources", eventSources, { hostWide: true });
	const entries = sources.verified ? sources.value : undefined;
	const c = catalog.verified ? catalog.value?.author : undefined;
	const ready = useWriteState(client) === "ready";
	const [section, setSection] = useState<SettingSection["name"]>();
	function start(row?: Automation, filter?: string, initialSection?: SettingSection["name"]) {
		if (!draft) {
			if (!c || (row ? !editable(row, c, entries) : !modes(c).length)) return;
			const initial = initialDraft(c, row, entries);
			if (!row && filter && projectChoices(c).some(p => p.value === filter)) initial.projectId = filter;
			store(initial);
			rename(row?.displayName ?? "");
			write({ ...prompt, text: row?.prompt ?? "" });
		}
		setSection(draft?.pending ? undefined : initialSection);
		show(true);
	}
	function clear() {
		store(undefined);
		rename(undefined);
		write(undefined);
		show(undefined);
	}
	return { scope, catalog, sources, entries, c, draft, store, visible: open && draft, close: () => show(undefined), clear,
		start, section, ready, client, title, rename, prompt: prompt.text, target };
}

type Author = ReturnType<typeof useAuthoring>;

export function useSchedulePreview(client: PairedClient | undefined, revision: number | undefined, zone: string, fields?: PreviewFields, generation?: number) {
	// Change identity before debouncing. A late read for a different selection
	// or connection must never enable Save.
	const key = JSON.stringify([revision, generation, zone, fields]);
	const query = useLive<AutomationPreview>(fields ? client : undefined, fields?.target === "worktree" ? fields.projectId : "", key, async (api, signal, previous) => {
		if (!fields) throw new HostError("previewAutomation");
		if (!previous) await new Promise<void>(resolve => {
			const timer = setTimeout(resolve, 250);
			signal.addEventListener("abort", () => { clearTimeout(timer); resolve(); }, { once: true });
		});
		// Refresh the reviewed DTSTART, including for cron conversions. An
		// untouched definition still inherits its anchor on the host.
		const input = previous && (fields.rrule || fields.cron) ? { ...fields, cron: undefined, rrule: previous.rrule } : fields;
		const result = await previewSchedule(api, signal, input, zone);
		// Bound automatic retries if the phone and host clocks disagree.
		if (previous && Date.parse(result.nextRuns[0]) <= Date.now()) throw new HostError("previewAutomation");
		return result;
	}, { watch: false });
	const refresh = useEffectEvent(query.refreshIfIdle);
	const expires = query.verified && query.value ? Date.parse(query.value.nextRuns[0]) : 0;
	useEffect(() => {
		if (!expires || query.loading) return;
		let timer: ReturnType<typeof setTimeout>;
		function check() {
			clearTimeout(timer);
			const delay = expires - Date.now();
			if (delay <= 0) void refresh();
			else timer = setTimeout(check, Math.min(delay, 2_147_483_647));
		}
		check();
		document.addEventListener("visibilitychange", check);
		return () => {
			clearTimeout(timer);
			document.removeEventListener("visibilitychange", check);
		};
	}, [expires, query.loading]);
	return { ...query, verified: expires > Date.now() };
}

function receiptChecked(cause: unknown) {
	if (!(cause instanceof HostError)) return false;
	const code = cause.body?.code;
	if (conversationError(code))
		return cause.status === 400 || cause.status === 409;
	return cause.status === 400 && (/^(INVALID_DRAFT_GRANT|INVALID_EVENT_TRIGGER|INVALID_AUTOMATION_(AGENT|ACCOUNT|APPROVAL|SETTINGS|MEMORIES|SCHEDULE)|AUTOMATION_(AGENT_UNAVAILABLE|MEMORIES_CHANGED))$/.test(code ?? "")) ||
		cause.status === 409 && (code === "AUTOMATION_REVISION_CONFLICT" || code === "AUTOMATION_SCHEDULE_ADVANCED" || code === "CHECKPOINT_CHANGED");
}

// Back retains the same draft in Workspace. Recreated drafts have a new
// identity, so neither the folder key nor device details enter phone storage.
const reviews = new WeakMap<ScheduleDraft, DraftReview>();

export function AutomationEditor({ author, draft: stored, host, row, current, saved, refresh, reset }: {
	reset?: React.ReactNode;
	author: Author; draft: ScheduleDraft; host: string; row?: Automation; current: boolean;
	saved: (row: Automation, memoryKey?: string) => void; refresh: () => void;
}) {
	const { scope, client, ready, catalog, entries, sources, title, rename, prompt, store: save, clear, close, target } = author;
	const draft = restoreGrant(stored, row);
	const { base, timing, pending, projectId = "" } = draft;
	const event = activeEvent(draft);
	const project = projectId || "";
	const switched = project !== (base?.projectId ?? "");
	const needsRead = project !== (target?.projectId ?? "");
	const scoped = useLive(needsRead ? client : undefined, project, "draft-capabilities",
		(api, signal) => capabilities(api, signal, project), { projectEventsOnly: true });
	const c = needsRead ? scoped.verified ? scoped.value?.author : undefined : author.c;
	const workspaceError = scoped.error && needsRead ? "Couldn’t verify this workspace. Refresh settings." : c && workspaceIssue(c, projectId, base && (base.projectId ?? ""));
	// Project only normal launch fields from the encrypted selection.
	const profile = selectionOf(draft.profile);
	const durable = useSaveDrafts();
	const [saving, busy] = useState(false);
	const lock = useRef(false);
	const lifetime = useRef<AbortController>(undefined);
	useLayoutEffect(() => {
		const controller = new AbortController();
		lifetime.current = controller;
		return () => controller.abort();
	}, []);
	const [reviewing, setReviewing] = useState(false);
	const [panel, show] = useState<"discard" | "compare" | "brief" | ReturnType<typeof reviewSave>>();
	const review = typeof panel === "object" ? panel : undefined;
	const [error, report] = useState("");
	const conflict = !!base && !!row && row.revision !== base.revision;
	const supported = c && !workspaceError && (!project || bridgeIdentifier(project)) && current && (!target || row && editable(row, c, entries));
	const reviewed = reviews.get(stored) ?? {};
	const agent = useScheduledAgent(client, c, profile, { ...reviewed, resolved: draft.resolved }, project);
	function store(next: ScheduleDraft, review = reviewed) {
		reviews.set(next, review);
		save(next);
	}
	function change(next: ScheduleDraft) {
		if (pending || lock.current) return;
		if (next.projectId !== draft.projectId) next = { ...next, draftGrant: undefined };
		const p = next.profile;
		const review = { ...reviewed };
		if (!p.useMemories) delete review.memory;
		else if (!profile.useMemories) review.memory = agent.memory.key;
		if (p.harness !== profile.harness || p.accountId !== profile.accountId) delete review.device;
		store(next, review);
		report("");
	}
	const first = agent.agents.find(a => a.effectiveReadiness === "ready") ?? agent.agents[0];
	useLayoutEffect(() => {
		if (saving || pending || !c) return;
		if (switched && projectId !== null && profile.approvalMode && !agent.policy.checking && agent.policy.modes.length && !agent.policy.effective) {
			store({ ...draft, profile: { ...profile, approvalMode: "" } });
		} else if (!profile.harness && first) store({ ...draft, profile: agent.choose(first.id) });
		else if (agent.current && !agent.current.issue && !draft.resolved)
			store({ ...draft, resolved: agent.current.resolved }, { ...reviewed, device: reviewed.device ?? agent.current.device });
	}, [saving, pending, c, switched, projectId, agent.policy.checking, agent.policy.modes.length, agent.policy.effective, first, agent.current?.resolved, agent.current?.issue, draft.resolved, profile.harness]);
	// A replay returns the original receipt even if a newer revision changed
	// the inherited settings. Keep that policy separate from the sparse PATCH.
	const policy = pending?.policy ?? conversationPolicy(draft, row);
	const source = useConversationSource(policy.continueConversation && !switched && c?.runDetail && current ? client : undefined, row);
	const chatChanges = conversationChanges(policy, row);
	const selection = { ...profile, ...policy, projectId, savedFile: draft.savedFile };
	// The daemon looks up receipts before rejecting a stale revision or
	// checking a new turn. Still verify current capabilities and login.
	const guardedRetry = pending && base && (pending.confirmCheckpointGeneration != null || row && row.revision > base.revision);
	const conversationBase = guardedRetry ? undefined : row;
	const chatProblem = c && conversationProblem(c.agents.find(a => a.harness === profile.harness), selection, conversationBase);
	const file = draft.savedFile === undefined ? row?.checkpointName || null : draft.savedFile;
	const fileChange = draft.savedFile !== undefined && (file || "") !== (row?.checkpointName || "");
	const fileError = c && draft.savedFile !== undefined && (fileChange && !supportsFile(c) ? unsupportedFile : fileIssue(file, c));
	const picker = useWorkflowPicker(client ? JSON.stringify([client.scope, client.continuity]) : "", entries ?? [], pending ? undefined : event?.github, event?.scope,
		async (body, signal) => (await client!.read("discoverAutomationWorkflows", { body }, signal)).body, client);
	// A locked retry replays the original scope, even if discovery would
	// need more pages. The live catalog is checked again before dispatch.
	const linear = useLinearPicker(client ? JSON.stringify([client.scope, client.continuity]) : "", entries ?? [],
		!pending && event?.linear !== undefined ? event : undefined,
		async (body, signal) => (await client!.read("discoverAutomationLinear", { body }, signal)).body, true);
	const needsLinear = event?.linear !== undefined && !pending && !linear.ready;
	const needsWorkflow = event?.github && !pending && !picker.selected;
	const entry = needsWorkflow || needsLinear ? undefined : sourceFor(entries, event?.scope, event?.linear !== undefined ? linearSource : event?.github ? event.github.opening ?? workflowSource : event?.source);
	const trigger = event && buildTrigger(event, entry);
	const triggers = entries?.length || event ? { picker, linear, client, sources: entries ?? [], automationId: target?.automationId } : undefined;
	const access = useDraftAccess(client, c, projectId, draft.draftGrant);
	const renew = !!(pending ? pending.grantChange?.draftGrant?.markPending :
		draft.draftGrant?.markPending && pendingSupported(c, draft.draftGrant));
	const pendingScope = renew ? JSON.stringify([client?.scope, client?.continuity, agent.current?.resolved, agent.current?.device,
		agent.memory.key, draft, title, prompt]) : undefined;
	const grantChange = grantFields(draft.draftGrant, row?.draftGrant, switched, renew);
	const invalid = (!pending && access.issue) || chatProblem?.message || fileError || (event ? needsLinear ? "Choose a verified Linear team, label and filters." : needsWorkflow ? event.github?.opening ? "Choose a verified repository." : "Choose a verified workflow." : !event.scope ? event.source === "ao.pr.merged" ? "Choose a repository." : "Choose a source project." : !entry ? "Source unavailable. Refresh host support." :
		!trigger ? "Choose a valid value for each filter or remove it." : undefined : c && scheduleIssue(c, timing));
	const changed = changes(draft);
	const fields: PreviewFields | undefined = !event && supported && agent.valid && !invalid && !conflict && !pending ?
		{ ...grantChange, ...workspaceFields(projectId), count: Math.min(3, c.maxPreviewCount), ...profile, ...chatChanges, ...changed, ...(fileChange && { checkpointName: file ?? "" }),
			...(target && { automationId: target.automationId }) } : undefined;
	const query = useSchedulePreview(client, base?.revision, timing.timezone, fields, row?.checkpointGeneration);
	const preview = fields && query.verified ? query.value : undefined;
	const scheduleChanged = event ? !trigger || !supportedTrigger(row?.trigger, entries) ||
		JSON.stringify(eventDraft(trigger)) !== JSON.stringify(eventDraft(row.trigger)) :
		!!base?.event || !!changed.rrule || !!changed.cron || !!changed.timezone;
	const { draftGrant, instructions } = editedDraftAccess(row, {
		...selection, draftGrant: draft.draftGrant, displayName: title, prompt, enabled: draft.enabled, savedFile: file,
	}, scheduleChanged, preview, (pending ? pending.grantChange : grantChange)?.draftGrant);
	const contextProblem = chatProblem ?? (policy.continueConversation && fields ?
		conversationError(query.error?.body?.code, query.error?.body?.message) : undefined);
	const problem = contextProblem?.message || invalid || (fields && query.error && (query.error.status === 400 ?
		query.error.body?.message || "Check the rule, time zone and agent." : "Couldn’t check the schedule. Refresh the preview."));
	const refreshAll = () => { access.refresh(); sources.refresh(); catalog.refresh(); if (needsRead) scoped.refresh(); agent.refresh(); refresh(); query.refresh(); };
	const writing = writingIssue(title, prompt);
	const disabled = saving || !!pending;
	const canPreview = !!preview || !!trigger && supported && agent.valid && !invalid && !conflict;
	const revokeOnly = !!(base && target && row && onlyRevoking(draft, row, title, prompt));
	const grantReady = !renew || pendingSupported(c, draftGrant) && (!pending || sameGrant(pending.grantChange?.draftGrant, draft.draftGrant));
	const allowed = !saving && grantReady && supported && ready && (revokeOnly ? !!c.draftGrantHostId : !invalid && !!title.trim() && !!prompt.trim() && !writing &&
		agent.valid && (!!pending || canPreview && !conflict && !access.checking));
	function saveChanges() {
		setReviewing(false);
		const decision = reviewSave(base && row && !pending && !revokeOnly ?
			scheduleReview(row, { ...profile, ...policy, projectId, prompt, savedFile: file }) : undefined, pendingScope);
		if (decision) show(decision);
		else void submit();
	}
	async function submit() {
		if (!allowed || !client || lock.current || !client.writable || renew && review?.pendingScope !== pendingScope) return;
		lock.current = true;
		busy(true);
		report("");
		const signal = lifetime.current!.signal;
		const guard = triggerGuard(client, project, trigger, draft.draftGrant?.projectId);
		const attempt = pending ?? { policy, revokeOnly, grantChange, requestId: crypto.randomUUID(), rrule: changed.rrule || changed.cron ? preview!.rrule : undefined,
			...chatChanges, confirmCheckpointGeneration: review?.generation, ...(fileChange && { checkpointName: file ?? "" }) };
		const body = { ...profile, ...attempt.grantChange,
			...(attempt.continueConversation !== undefined && { continueConversation: attempt.continueConversation }),
			...(attempt.compactAfterSuccess !== undefined && { compactAfterSuccess: attempt.compactAfterSuccess }),
			...(attempt.checkpointName !== undefined && { checkpointName: attempt.checkpointName }), displayName: title.trim(), prompt: prompt.trim(), requestId: attempt.requestId };
		let sent = false;
		const dispatched = () => { sent = true; };
		try {
			// Save the identity in the same encrypted store as the editable
			// fields before handing the mutation to the native transport.
			store({ ...draft, pending: attempt });
			await durable();
			const { author: fresh } = await capabilities(client, signal, project);
			if (revokeOnly && target && base && row) {
				if (!fresh?.draftGrantHostId || !fresh.conditionalUpdates || !guard.current()) throw new Error();
				const result = await client.write("updateAutomation", { automationId: target.automationId, body: {
					requestId: attempt.requestId, expectedRevision: base.revision, revokeDraftGrant: true,
				} }, guard, signal, dispatched);
				if (signal.aborted || client.signal.aborted || guard.continuity !== client.continuity) return;
				const receipt = checkReceipt(result.body.automation, row, project);
				if (receipt.draftGrant || receipt.revision !== base.revision + 1) throw new Error();
				clear();
				client.invalidate();
				saved(receipt, reviewed.memory);
				return;
			}
			if (!fresh || conversationIssue(fresh.agents.find(a => a.harness === profile.harness), selection, conversationBase) ||
				attempt.checkpointName !== undefined && !supportsFile(fresh) || workspaceIssue(fresh, projectId, base && (base.projectId ?? ""))) throw new HostError("getAutomationCapabilities", 501);
			if (attempt.grantChange?.revokeDraftGrant && !fresh.draftGrantHostId ||
				renew && !pendingSupported(fresh, draftGrant) ||
				(!pending || renew) && draft.draftGrant && await recheckGrant(client, signal, fresh, projectId, draft.draftGrant, pending?.grantChange?.draftGrant)) {
				report("Draft permission changed. Review the destination and lane before saving.");
				if (!pending) store({ ...draft, pending: undefined });
				refreshAll();
				return;
			}
			if (!await agent.recheck(client, fresh, signal)) {
				if (signal.aborted) return;
				report("Agent settings changed. Review the login, model, policy and memories before saving.");
				if (!pending) store({ ...draft, pending: undefined });
				refreshAll();
				return;
			}
			if (!pending && !trigger && Date.parse(preview!.nextRuns[0]) <= Date.now()) throw new Error();
			// A lost timer receipt can outlive a later edit to an event trigger.
			const verified = trigger || base?.event || row?.trigger?.kind === "event" ? await eventSources(client, signal) : undefined;
			if ((trigger ? !supportedTrigger(trigger, verified) : scheduleIssue(fresh, timing)) ||
				row && !editable(row, fresh, verified) || !guard.current()) throw new Error();
			const result = base && target ?
				await client.write("updateAutomation", { automationId: target.automationId, body: {
					...body, ...(attempt.confirmCheckpointGeneration !== undefined && { confirmCheckpointGeneration: attempt.confirmCheckpointGeneration }),
					...(switched || project || attempt.grantChange?.draftGrant ? workspaceFields(projectId) : {}), expectedRevision: base.revision,
					...(trigger ? { trigger } : { ...(base.event && { trigger: { kind: "timer" as const } }), timezone: changed.timezone, rrule: attempt.rrule }),
				} }, guard, signal, dispatched) :
				await client.write("createAutomation", { body: { ...body, ...workspaceFields(projectId), kind: "worker",
					enabled: draft.enabled, ...(trigger ? { trigger } : { timezone: timing.timezone, rrule: attempt.rrule! }) } }, guard, signal, dispatched);
			const receipt = checkReceipt(result.body.automation, row, project);
			if (signal.aborted || client.signal.aborted || guard.continuity !== client.continuity) return;
			if (renew && !receipt.draftGrant?.markPending || !unknownPendingGrant(draft) && !matchesGrantReceipt(receipt.draftGrant, attempt.grantChange?.draftGrant ?? draft.draftGrant) ||
				!!receipt.continueConversation !== policy.continueConversation || !!receipt.compactAfterSuccess !== policy.compactAfterSuccess ||
				attempt.checkpointName !== undefined && (receipt.checkpointName || "") !== attempt.checkpointName ||
				receipt.displayName !== body.displayName || receipt.prompt !== body.prompt || (trigger ?
				!supportedTrigger(receipt.trigger, verified) || JSON.stringify(eventDraft(receipt.trigger)) !== JSON.stringify(eventDraft(trigger)) :
				!timer(receipt.trigger) || receipt.timezone !== timing.timezone) ||
				receipt.enabled !== draft.enabled || Object.entries(selectionOf(receipt)).some(([k, v]) => profile[k as keyof typeof profile] !== v) ||
				receipt.revision !== (base?.revision ?? 0) + 1 && receipt.revision !== base?.revision) throw new Error();
			clear();
			client.invalidate();
			saved(receipt, reviewed.memory);
		} catch (cause) {
			if (signal.aborted) return;
			const outcome = classify(cause);
			// A refused retry says nothing about the original dispatch. Only a
			// definitive response after the daemon's receipt lookup can unlock it.
			if (pending ? sent && receiptChecked(cause) : !sent || outcome === "conflict" || outcome === "rejected") {
				store({ ...draft, pending: undefined });
				report(cause instanceof HostError && cause.body?.code === "CONVERSATION_INCOMPATIBLE" ? cause.body.message || "Incompatible conversation. Review run context." :
					outcome === "conflict" ? "The automation changed. Check the current version before saving again." :
					cause instanceof HostError && cause.status === 400 ? cause.body?.message || "Check the instructions and schedule." :
						"Couldn’t save. Check the host and settings before trying again.");
			}
			refreshAll();
		} finally {
			guard.dispose();
			lock.current = false;
			if (!signal.aborted) busy(false);
		}
	}
	const dismiss = () => show(undefined);
	const needsChoice = !profile.approvalMode && agent.policy.modes.length && agent.issue === agent.policy.issue;
	const canReviewMemory = agent.confirmMemory && (!pending || profile.memoryScope === agent.memoryScope);
	const defaults = pending && agent.changed && agent.current;
	const confirming = canReviewMemory || agent.confirmDevice || defaults;
	const staleReview = review?.pendingScope !== pendingScope || review?.generation !== undefined && review.generation !== (row?.checkpointGeneration ?? 0);
	const contextIssue = contextProblem?.message || fileError;
	const issue = access.issue ? { section: "Work items" as const, message: access.issue } : contextIssue ? { section: "Run context" as const, message: contextIssue } : workspaceError ? { section: "Workspace" as const, message: workspaceError } : agent.issue && !confirming && !needsChoice ? { section: "Agent" as const, message: agent.issue } :
		problem ? { section: triggers ? "Trigger" as const : "Schedule" as const, message: problem } : writing ? { message: writing } : undefined;
	return <BriefEditor title={base ? "Edit automation" : "New automation"} initialSection={author.section} subtitle={join(host, base ? "Based on v" + base.revision : "Draft")}
		label="Automation draft" settingsTitle="Automation settings" refresh={refreshAll}
		close={() => { if (!lock.current) close(); }} disabled={disabled} edited={() => report("")}
		progress={saving ? "Saving…" : !agent.valid && !agent.issue ? "Checking available agents…" : fields && !preview && !problem ? "Checking schedule…" : undefined}
		heading={<WorkTitle scope={scope} mode="queue" placeholder="Name your automation" title={title} rename={rename} />}
		brief={<DraftField scope={scope} label="Instructions" placeholder="What should the agent do each time?" showLabel readOnly={disabled} />} attachments={null}
		settingsSummary={join(projectId === null ? "Choose project" : project || "No repository", agent.name, effortLabel(profile.effort), event?.linear !== undefined ? "Label added" : event?.github ? openingFor(event.github.opening)?.title ?? "Workflow completed" : event ? eventName(event.source) : timingLabel(timing))}
		sections={catalog.value?.author ? scheduleSections({ draftGrant, access, triggers, source, reset: !switched && !conflict && !pending && reset, contextProblem, schedule: row, agent, refresh: refreshAll, c: c ?? catalog.value.author, workspaceError, draft, change, preview,
			issue: problem || (event ? undefined : agent.issue ? agent.issue : conflict ? "Compare versions before previewing this schedule." :
				!supported ? "Refresh host support to preview." : undefined), retry: !event && query.error ? refreshAll : undefined }) : []}
		issue={!disabled && !conflict ? issue : undefined}
		notices={saving ? <p role="status">Saving changes… Checking the host for confirmation.</p> : <>
			{row?.draftGrant?.markPending && !draftGrant?.markPending && !unknownPendingGrant(draft) && <small>{revokePending}</small>}
			{row?.draftGrant && !unknownPendingGrant(draft) && <small>{draftPermission(draftGrant)}</small>}
			{base && !pending && <small>Changes apply to future runs. Earlier runs keep their original settings.</small>}
			{defaults && <button className="secondary" onClick={() => store({ ...draft, resolved: defaults.resolved })}>
				Use these defaults · {agent.recipient} · {agent.modelLabel}</button>}
			{agent.confirmDevice && <button className="secondary" onClick={() =>
				store({ ...draft }, { ...reviewed, device: agent.current?.device })}>Confirm login · {agent.recipient}</button>}
			{canReviewMemory && <button className="secondary" onClick={() =>
				store({ ...draft, profile: { ...profile, memoryScope: agent.memoryScope! } }, { ...reviewed, memory: agent.memory.key })}>
				Confirm {agent.memoryScope} memories for future runs{project && agent.memoryScope === "host" && " (fallback)"}</button>}
			{pending && agent.issue && !confirming && <button className="ghost" onClick={refreshAll}>{agent.issue} Refresh settings</button>}
			{pending && <div className="automation-warning">
				<p role="alert">Save unconfirmed. Check Automations first. Retry uses the same request and may complete the save.</p>
				<button className="ghost" disabled={saving} onClick={() => { close(); refresh(); }}>Check {base ? "saved automation" : "Automations"}</button>
			</div>}
			{sources.error && !sources.error.unsupported && <button className="ghost" onClick={sources.refresh}>Refresh event sources</button>}
			{!supported && !workspaceError && !scoped.loading && <button className="ghost" onClick={refreshAll}>Draft kept. Refresh host support to save.</button>}
			{conflict && <button className="secondary" onClick={() => show("compare")}>Automation changed · Compare versions</button>}
			{error && !conflict && <p role="alert">{error}</p>}
		</>}
		actions={<><button className="secondary" disabled={saving} onClick={close}>Close</button>
			<button disabled={!allowed} onClick={() => pending ? saveChanges() : setReviewing(true)}>
				{saving ? "Saving…" : pending ? "Retry save" : <>Review<ArrowRight /></>}</button></>}
		more={done => <>
			<button className="ghost" disabled={!canPreview || !prompt.trim()} onClick={() => { done(); show("brief"); }}><FileText />Preview full brief</button>
			<button className="ghost danger" disabled={saving} onClick={() => { done(); show("discard"); }}><Trash2 />Discard edits</button>
		</>}>
		{reviewing && <Sheet back title={base ? "Review changes" : "Review automation"} subtitle={host} close={() => setReviewing(false)}
			actions={<><button className="secondary" onClick={() => setReviewing(false)}>Edit</button>
				<button disabled={!allowed} onClick={saveChanges}>{base ? "Save changes" : draft.enabled ? "Create automation" : "Create paused"}</button></>}>
			<section className="schedule-detail">
				<div className="automation-heading"><strong>{title}</strong><div className="schedule-prompt">{prompt}</div></div>
				<div className="automation-review">
					{!base && <SettingSwitch label="Start paused" enabled={!draft.enabled} disabled={disabled}
						help="Only run after you resume." change={paused => change({ ...draft, enabled: !paused })} />}
					{(draft.enabled || base) && <strong>{!draft.enabled ? "Stays paused" : event ? "Listen for new events" :
						preview ? join(base ? "Next start" : "First start", scheduleClock(timing.timezone)(preview.nextRuns[0]), timing.timezone) : "Checking schedule…"}</strong>}
					<p>{event ? triggerLabel(trigger, client, entries) : join(timingLabel(timing), timing.timezone)}</p>
				</div>
				<strong>Future runs</strong>
				<dl className="automation-facts">
					<div><dt>Workspace</dt><dd>{project || "No repository"}</dd></div>
					<div><dt>Agent</dt><dd>{agent.recipient}</dd></div>
					<div><dt>Model</dt><dd>{agent.modelLabel}</dd></div>
					<div><dt>Approval policy</dt><dd>{agent.policy.summary}</dd></div>
					<div><dt>AO memories</dt><dd>{profile.useMemories ? agent.memory.note : "Off"}</dd></div>
					<div><dt>Run context</dt><dd>{join(conversationLabel(policy), file)}</dd></div>
					<div><dt>Work items</dt><dd>{draftPermission(draftGrant, draft.enabled)}</dd></div>
				</dl>
				<Checkouts project={project} rows={preview?.repositories} />
				{draftGrant?.markPending && <p className="request-notice">{pickupWarning}</p>}
				<button className="ghost" disabled={!canPreview} onClick={() => show("brief")}><FileText />Preview full brief</button>
				<small>Working files are discarded after each run. Reports remain in history.</small>
				{!allowed && <p role="alert">{conflict ? "Automation changed. Compare versions before saving." :
					issue?.message || agent.issue || "Check the connection and settings before saving."}</p>}
			</section>
		</Sheet>}
		{review && <Sheet title={review.title} subtitle={review.pendingScope ? host : undefined} close={dismiss} actions={<>
			<button className="secondary" onClick={dismiss}>Cancel</button>
			<button disabled={!allowed || staleReview} onClick={() => { dismiss(); void submit(); }}>{review.action}</button>
		</>}>
			{staleReview && <p role="alert">{review.pendingScope ? "Settings changed. Close and review the grant again." : "Run context changed. Close and review the latest checkpoint."}</p>}
			{review.pendingScope && draftGrant && <>
				<strong>AO agent · {agent.recipient}</strong>
				<p>{agent.modelLabel} · Tool approval policy · {agent.policy.summary}</p>
				<strong>Destination · {pendingDestination(draftGrant, c?.workspaceProjects, access.options)}</strong>
				<small>{pendingLimits(draftGrant)}</small>
				<strong>{planningSettings(draftGrant.lead)}</strong>
				<small>{downstream}</small>
				<p className="request-notice">{pickupWarning}</p>
				<p>{pendingHelp} {pendingEffect}</p>
			</>}
			{review.switched && <strong>Current · {base?.projectId || "No repository"}</strong>}
			<p>Next run · {project || "No repository"}</p>
			<p>{conversationLabel(policy)}</p>
			{review.warning && <p>{review.warning}</p>}
			<Checkouts project={project} rows={preview?.repositories} />
			{!review.pendingScope && <p>{agent.recipient} · {agent.modelLabel}</p>}
			{(!review.pendingScope || row && row.approvalMode !== profile.approvalMode) && <p>Approval policy · {row && row.approvalMode !== profile.approvalMode && policyLabel(row) + " → "}{agent.policy.summary}</p>}
			<p>AO memories · {row?.useMemories ? row.memoryScope : "Off"} → {profile.useMemories ? agent.memory.note : "Off"}</p>
			{!review.pendingScope && <p>{draftPermission(draftGrant)}</p>}
			{review.description}
		</Sheet>}
		{panel === "brief" && (canPreview ? <AgentBrief entries={entries} source={source} policy={policy} savedFile={file} trigger={trigger} schedule={row} draftGrant={draftGrant} agent={agent}
			profile={profile} project={project} enabled={draft.enabled} prompt={prompt}
			preview={preview && { ...preview, workerInstructions: instructions }} close={dismiss} /> :
			<Sheet title="Agent brief" close={dismiss}><p role="status">{problem || "Checking schedule…"}</p></Sheet>)}
		{panel === "discard" && <Confirmation title="Discard changes?" cancelLabel="Keep editing" cancel={dismiss}
			confirmLabel="Discard edits" confirm={clear}>
			{pending ? "The save may already have succeeded. Discarding removes the phone copy and its retry ID." :
				"Only the phone draft will be removed. Saved automations and previous runs stay as they are."}
		</Confirmation>}
		{panel === "compare" && row && base && <Sheet title="Automation changed" close={dismiss} actions={<>
			<button className="secondary" onClick={dismiss}>Keep editing</button>
			<button disabled={!supported || !!pending} onClick={() => {
				store(rebaseSchedule(draft, initialDraft(c!, row, entries)));
				report("Review your replacement settings before saving.");
				dismiss();
			}}>Use my edits</button>
		</>}>
			<button className="ghost" disabled={!current || !!pending} onClick={() => show("discard")}>Discard edits and return to saved automation</button>
			<strong>Current on host · v{row.revision}</strong>
			<p>{join(row.displayName, row.timezone, row.projectId || "No repository")}</p>
			<p>{conversationLabel(row)}</p>
			<p>{draftPermission(row.draftGrant)}</p>
			<p>Saved file · {row.checkpointName || "Off"}</p>
			<dl className="review-facts"><LaunchFacts row={row} /></dl>
			<div className="schedule-prompt">{timer(row.trigger) ? row.rrule : triggerLabel(row.trigger, client, entries)}{"\n"}{row.prompt}</div>
			<strong>Your edits · based on v{base.revision}</strong>
			<p>{join(title, !event && timing.timezone, project || "No repository")}</p>
			<p>{conversationLabel(policy)}</p>
			<p>{draftPermission(draft.draftGrant)}</p>
			<p>Saved file · {file ?? "Off"}</p>
			<dl className="review-facts"><LaunchFacts row={profile} /></dl>
			<div className="schedule-prompt">{event ? triggerLabel(trigger, client, entries) : ruleText(timing)}{"\n"}{prompt}</div>
			<small>Use my edits prepares your name, instructions, agent, approval policy, memory access and schedule to replace the host version. Active or paused status stays as on the host.</small>
		</Sheet>}
	</BriefEditor>;
}

export function ScheduleState({ unavailableLinear, author, row, current, refresh, confirmed, agent, held, canEdit, shortcut }: {
	shortcut?: boolean;
	canEdit: boolean;
	unavailableLinear?: boolean; held?: boolean;
	author: Author; agent: ScheduledAgent; row: Automation; current: boolean; refresh: () => void; confirmed: (text: string) => void;
}) {
	const { client, ready, scope } = author;
	const [review, choose] = useState<(Automation & { resolved?: string; device?: string })>();
	const active = useRef<AbortController | null>(null);
	useLayoutEffect(() => () => active.current?.abort(), [client]);
	const [saving, busy] = useState(false);
	const [notice, report] = useView(scope, "stateNotice", "");
	const lock = useRef(false);
	const pause = review?.enabled ?? row.enabled;
	const label = pause ? "Pause" : "Resume";
	const access = useDraftAccess(client, author.c, row.projectId, review && !pause ? review.draftGrant : undefined);
	const contextProblem = author.c && conversationIssue(author.c.agents.find(a => a.harness === row.harness), row, row);
	const eligible = current && ready && (pause || canEdit && !unavailableLinear && !held && agent.valid && !contextProblem);
	const stale = review && (review.revision !== row.revision || review.enabled !== row.enabled || !pause &&
		(review.resolved !== agent.current?.resolved || review.device !== agent.current?.device));
	async function apply() {
		if (access.issue || access.checking || !eligible || !client || !review || stale || lock.current) return;
		lock.current = true;
		busy(true);
		// A revision-checked pause must work even after the owner is archived.
		const guard = pause ? client.guard("", []) : triggerGuard(client, review.projectId, review.trigger, review.draftGrant?.projectId);
		const control = new AbortController();
		active.current = control;
		const { signal } = control;
		report("Change unconfirmed. Check the current status before trying again.");
		try {
			if (!pause) {
				const { author: fresh } = await capabilities(client, signal, review.projectId);
				const sources = timer(review.trigger) ? undefined : await eventSources(client, signal);
				if (!fresh || conversationIssue(fresh.agents.find(a => a.harness === review.harness), review, review) || !editable(review, fresh, sources) || review.draftGrant && await recheckGrant(client, signal, fresh, review.projectId, review.draftGrant) || !await agent.recheck(client, fresh, signal) || !guard.current()) {
					report("Couldn’t verify the saved login, model, approval policy or memories. Edit settings before resuming.");
					author.catalog.refresh();
					agent.refresh();
					return;
				}
			}
			const body = { expectedRevision: review.revision, enabled: !pause, requestId: crypto.randomUUID() };
			const result = await client.write("updateAutomation", { automationId: review.id, body }, guard, signal);
			const saved = checkReceipt(result.body.automation, review);
			if (client.signal.aborted || client.continuity !== guard.continuity || saved.enabled !== !pause ||
				saved.revision !== review.revision + 1) return;
			report(undefined);
			confirmed(pause ? "Automation paused" : "Automation resumed");
		} catch (cause) {
			if (cause instanceof HostError && cause.status === 409) report("Automation changed. Review its current status.");
			else if (classify(cause) === "rejected") report("Change declined. Check the current agent and schedule.");
		} finally {
			active.current = null;
			lock.current = false;
			busy(false);
			choose(undefined);
			guard.dispose();
			client.invalidate();
			refresh();
		}
	}
	const button = <button className="ghost" disabled={!eligible || saving}
		onClick={() => choose({ ...row, resolved: agent.current?.resolved, device: agent.current?.device })}>
		{pause ? <CirclePause /> : <Play />}{label}
	</button>;
	return <>
		{notice && !saving && <p role="status">{notice}</p>}
		<HeaderOptions more>{button}</HeaderOptions>
		{shortcut && !row.enabled && !held && button}
		{review && <Confirmation title={label + " this automation?"} confirmLabel={saving ? "Saving…" : label}
			cancel={() => { if (!lock.current) choose(undefined); }} confirm={apply} disabled={!eligible || !!access.issue || access.checking || stale || saving}>
			<strong>{review.displayName}</strong>
			{!pause && !stale && <><br />{agent.recipient}</>}
			{access.issue && <span role="alert">{access.issue}</span>}
			{access.paused && <span>{pausedLane}</span>}
			{!pause && review.draftGrant && <><br />{draftPermission({ ...review.draftGrant, markPending: false })}</>}
			<br />{pause ? pauseEffects : resumeEffects}
			{!pause && review.trigger?.source === linearSource && <><br />{linearFirstScan}</>}
			{stale && <span role="alert"><br />Automation changed. Close and check its current status.</span>}
		</Confirmation>}
	</>;
}
