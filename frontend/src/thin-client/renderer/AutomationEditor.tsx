import { selectedLinear, linearFirstScan, linearGuidance } from "../../../../packages/product-ui/src/linear-source";
import { useLinearPicker } from "../../../../packages/product-ui/src/LinearPicker";
import { connectedHost } from "../../renderer/lib/host-clients";
import { selectedWorkflow } from "../../../../packages/product-ui/src/workflow-source";
import { useWorkflowPicker } from "../../../../packages/product-ui/src/WorkflowPicker";
import { EventCard, EventTest, TriggerFields, useFilterTest } from "./AutomationEvents";
import { mergeSource } from "../../../../packages/product-ui/src/automation-merge";
import { type Entry, sameTrigger, supportedSource, triggerFor } from "./automation-events";
import { DraftSettings, useDraftAccess } from "./AutomationDrafts";
import { agentLabel } from "../../renderer/lib/agent-options";
import { grantFields, draftPermission, downstream, pendingHelp, pendingEffect, pickupWarning, planningSettings, pendingDestination, pendingLimits, revokePending, pendingSupported } from "../../../../packages/product-ui/src/schedule-drafts";
import { openComposerModelPicker } from "../../renderer/lib/composer-shortcuts";
import { compactHelp, conversationIssue, conversationLabel, conversationSupport, conversationProblem, memoryHistory } from "../../../../packages/product-ui/src/schedule-conversation";
import { pauseEffects, resumeEffects } from "../../../../packages/product-ui/src/automation-control";
import { fileIssue, filePolicy, reportsPolicy, supportsFile, unsupportedFile } from "../../../../packages/product-ui/src/schedule-file";
import { disposable, editedDraftAccess, projectChoices, reviewSave, scheduleReview, workspaceIssue } from "../../../../packages/product-ui/src/schedule-workspace";
import { SettingsOptionMenu } from "../../renderer/components/settings/SettingsOptionMenu";
import { AutomationControls } from "./AutomationControls";
import { Repositories } from "./AutomationRepositories";
import { useQueryClient } from "@tanstack/react-query";
import { useBlocker } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { ArrowLeft, Pencil } from "../../renderer/components/app-icons";
import { ConfirmDialog } from "../../renderer/components/ConfirmDialog";
import { noDragStyle, PageTopbar, PageTopbarTitle } from "../../renderer/components/PageTopbar";
import { Button } from "../../renderer/components/ui/button";
import { Input } from "../../renderer/components/ui/input";
import { Switch } from "../../renderer/components/ui/switch";
import { useBackNavigation } from "../../renderer/lib/back-navigation";
import type { RemoteHost } from "../../renderer/lib/remote-hosts";
import { eventSummary } from "./AutomationShared";
import { useAutomationAgent } from "./useAutomationAgent";
import { AgentFields, AgentSummary, modelSummary } from "./AutomationAgent";
import { control, field, multiline, ScheduleFields, Upcoming } from "./AutomationSchedule";
import {
	canToggle, changes, describe, editable, policies, memoryLabel, policyError, policyLabel, mutation, onlyRevoking, previewInput, rebase, ruleChanged, scheduleError, startEditing, supported,
	type Draft, type Editing,
} from "./automation-draft";
import {
	ConversationError, SaveRejected, saveAutomation, discoverLinear, discoverWorkflows, useAutomation, useEventSources, useConversationSource, useAutomationPreview, type Automation, type Capabilities,
} from "./automation-queries";

type Props = {
	host: RemoteHost;
	caps?: Capabilities;
	checkingCapabilities: boolean;
	recheckCapabilities: () => Promise<Capabilities | undefined>;
	edit: Editing;
	setEdit: (edit: Editing) => void;
	close: (saved?: Automation) => void;
	refresh: () => void;
	reconnect?: () => void;
};

function Comparison({ label, draft, entries }: { label: string; draft: Draft; entries: Entry[] }) {
	return <section className="min-w-0 space-y-1 text-sm select-text [overflow-wrap:anywhere]">
		<h3 className="font-semibold">{label}</h3>
		<p>{draft.displayName} · {draft.enabled ? "Active" : "Paused"}</p>
		<p className="whitespace-pre-wrap">{describe(draft, entries)}{!draft.event && " · " + draft.timezone}</p>
		<p>{draft.projectId || "No repository"}</p>
		<p>{[draft.harness, draft.accountId, draft.model, draft.effort].join(" · ")}</p>
		<p>{policyLabel(draft.harness, draft.approvalMode)} · {memoryLabel(draft)}</p>
		<p>{conversationLabel(draft)}</p>
		<p>{draftPermission(draft.draftGrant)}</p>
		<p>Saved file · {draft.savedFile ?? "Off"}</p>
		<p className="whitespace-pre-wrap">{draft.prompt}</p>
	</section>;
}

export function AutomationEditor({ host, caps, checkingCapabilities, recheckCapabilities, edit, setEdit, close, refresh, reconnect }: Props) {
	const { base, draft, pending, toggle } = edit;
	const cache = useQueryClient();
	const current = useAutomation(host, base?.id ?? "", !!base);
	const [review, confirm] = useState<ReturnType<typeof reviewSave>>();
	const [comparing, setComparing] = useState(false);
	const [conflict, setConflict] = useState(false);
	const [error, setError] = useState("");
	const [busy, setBusy] = useState(false);
	const sending = useRef(false);
	const [discard, setDiscard] = useState<{ resolve?: (blocked: boolean) => void }>();
	const renew = !toggle && !!(pending ? pending.write.body.draftGrant?.markPending :
		draft.draftGrant?.markPending && pendingSupported(caps, draft.draftGrant));
	const submitted = pending ? pending.write.body.draftGrant : grantFields(draft.draftGrant, base?.draftGrant, draft.projectId !== base?.projectId, renew).draftGrant;
	const pausing = toggle && !draft.enabled;
	const catalog = useEventSources(host, !toggle || !pausing && draft.subscription?.linear !== undefined);
	const entries = catalog.isError || host.status !== "connected" ? [] : catalog.data ?? [];
	const summary = changes(edit, submitted, entries);
	// Include text retained in inactive fields, but switching editor modes
	// without changing the schedule needs no discard confirmation.
	const dirty = !!pending || (!toggle && (summary.length > 0 ||
		JSON.stringify({ ...draft, repeat: edit.initial.repeat }) !== JSON.stringify(edit.initial)));
	const leave = () => {
		if (sending.current) return;
		if (dirty) setDiscard({});
		else close();
	};
	useBackNavigation(!toggle, leave, 1);
	useBlocker({
		disabled: !dirty && !busy,
		enableBeforeUnload: dirty || busy,
		shouldBlockFn: () => sending.current || !!discard || new Promise<boolean>(resolve => setDiscard({ resolve })),
	});

	const online = host.status === "connected";
	const available = online && supported(caps) && (base?.target !== "worktree" || !!caps?.worktree);
	const options = caps ?? edit.capabilities;
	const event = draft.event;
	const sub = draft.subscription;
	const github = event && sub?.github;
	const picker = useWorkflowPicker(online ? JSON.stringify([host.hostId, host.url, host.revision]) : "", entries,
		github || undefined, sub?.scope, (body, signal) => discoverWorkflows(host, body, signal), connectedHost(host.hostId));
	const isLinear = event && sub?.linear !== undefined;
	const linear = useLinearPicker(online ? JSON.stringify([host.hostId, host.url, host.revision]) : "", entries,
		isLinear && !pausing ? sub : undefined, (body, signal) => discoverLinear(host, body, signal), !toggle);
	const entry = isLinear ? linear.ready ? selectedLinear(entries, sub.scope) : undefined : github && !picker.selected ? undefined : github && !github.opening ? selectedWorkflow(entries, sub.scope)
		: entries.find(e => e.source.id === sub?.source && e.source.scope === sub?.scope);
	// A paused stream retains its last poll error until someone subscribes again.
	const sourceAvailable = entry && !entry.health.resyncRequired;
	const trigger = event && sourceAvailable ? triggerFor(draft.subscription, entry.source) : undefined;
	const lostSource = !toggle && edit.initial.event && !supportedSource(base?.trigger, entries);
	const eventProblem = lostSource ? "Saved event source unavailable. Your edits have been kept."
		: !event ? undefined : isLinear && !linear.ready ? "Choose a verified Linear team, label and filters." : github && !picker.selected ? github.opening ? "Choose a verified repository." : "Choose a verified workflow." : !draft.subscription?.scope ? sub?.source === mergeSource ? "Choose a repository." : "Choose a source project."
		: !sourceAvailable ? "Source unavailable. Check the connection and try again."
		: !trigger ? "Finish the filter to see matching examples." : undefined;
	const selection = useAutomationAgent(host, pausing ? undefined : caps, draft, edit.selecting, edit.logins);
	// Only an existing default binding for this agent can follow a new
	// named login. A fresh CLI choice must not silently switch billing.
	const followsDefault = base?.harness === draft.harness && !base.accountId;
	const loginChanged = !followsDefault && !edit.selecting && !draft.accountId && !!selection.defaultAccountId;
	const initial = selection.initial;
	useEffect(() => {
		if (!initial || checkingCapabilities || pending || sending.current) return;
		setEdit({ ...edit, selecting: false, draft: { ...draft, ...initial },
			initial: draft.harness ? edit.initial : { ...edit.initial, ...initial } });
	}, [edit, draft, initial, checkingCapabilities, pending, setEdit]);
	const stale = conflict || !!(base && current.data && current.data.revision !== base.revision);
	const canTest = !toggle && !stale && !pending && available && !current.error && !eventProblem;
	const test = useFilterTest(host, base, canTest ? trigger : undefined, entry?.source, true);
	const projects = projectChoices(options);
	const switched = draft.projectId !== edit.initial.projectId;
	const workspaceError = caps && workspaceIssue(caps, draft.projectId, base?.projectId);
	const source = selection.choice?.memoryStatus === "available" ? selection.choice.memoryScope : undefined;
	const reviewMemory = draft.useMemories && (source === "host" || source === "project") &&
		(source !== draft.memoryScope || edit.memoryKey !== selection.choice?.memoryKey);
	const chatSupport = conversationSupport(selection.choice);
	// The daemon looks up receipts before rejecting a stale revision or
	// checking a new turn. Still verify current capabilities and login.
	const guardedRetry = pending?.write.id !== undefined && (pending.write.body.confirmCheckpointGeneration != null ||
		base && current.data && current.data.revision > base.revision);
	const conversationBase = guardedRetry ? undefined : current.data ?? base;
	const chatProblem = caps && conversationProblem(selection.choice, draft, conversationBase);
	const chatError = chatProblem?.message;
	const chatSource = useConversationSource(host, current.data, !!caps?.runDetail && draft.continueConversation && !switched);
	const fileError = supportsFile(options) ? fileIssue(draft.savedFile, options)
		: draft.savedFile !== edit.initial.savedFile ? unsupportedFile : undefined;
	const access = useDraftAccess(host, caps, draft.projectId, pausing ? undefined : draft.draftGrant);
	const invalid = access.issue || eventProblem || chatError || fileError || workspaceError || reviewMemory && "Review the new memory source or turn memories off." || caps && !event && scheduleError(draft, caps);
	useEffect(() => {
		if (!switched || draft.projectId === null || !caps || checkingCapabilities || !draft.approvalMode || pending || busy || !selection.choice) return;
		if (!policies(selection.choice).some(mode => mode === draft.approvalMode))
			setEdit({ ...edit, draft: { ...draft, approvalMode: "" } });
	}, [switched, caps, checkingCapabilities, draft, pending, busy, selection.choice, edit, setEdit]);
	const preview = useAutomationPreview(host,
		available && !event && !pausing && !pending && !stale && !invalid && !loginChanged && selection.valid && caps ? previewInput(edit, caps) : undefined, current.data ?? base);
	const contextProblem = chatProblem ?? (draft.continueConversation && preview.error instanceof ConversationError && preview.error.problem);
	const result = preview.isEnabled && !preview.error && (!draft.projectId || !preview.isFetching) ? preview.data : undefined;
	const triggerEdited = event ? !trigger || !sameTrigger(base?.trigger, trigger)
		: ruleChanged(edit) || draft.timezone.trim() !== edit.initial.timezone;
	const { draftGrant, instructions } = editedDraftAccess(base, draft, triggerEdited, result, submitted);
	const recipient = [draft.harness && agentLabel(draft.harness), selection.accountLabel || draft.accountId || "Default login"].filter(Boolean).join(" · ");
	const pendingScope = renew ? JSON.stringify([host.revision, host.url, draft, selection.loginKey, selection.model?.id, selection.effort, edit.memoryKey]) : undefined;
	const bytes = new TextEncoder().encode(draft.prompt.trim()).length;
	const validName = !!draft.displayName.trim() && [...draft.displayName.trim()].length <= 120;
	const validTrigger = event ? test.ready && !catalog.isFetching : !!result && !preview.isFetching;
	const validFields = validName && bytes > 0 && bytes <= 4096 && !invalid && validTrigger;
	const validBase = !base || (!!current.data && !current.error && (toggle ? canToggle(current.data) : editable(current.data)) && summary.length > 0);
	// Revocation alone does not launch a worker. Keep the narrow write
	// available even if the saved login can no longer produce a preview.
	const revokeOnly = onlyRevoking(edit);
	const ready = available && (!renew || pendingSupported(caps, draftGrant)) && (revokeOnly ? !!caps?.draftGrantHostId && (!!pending || !stale && validBase) :
		(pausing || (!loginChanged && !checkingCapabilities && selection.ready && !reviewMemory && !chatError)) && (!!pending || (!stale && validBase && (pausing || !access.issue && !access.checking && (toggle && event && (!isLinear || !!trigger) || validFields)))));
	const change = (patch: Partial<Draft>) => {
		if (sending.current || pending) return;
		setError("");
		// An account pick can race the capabilities read that applies defaults.
		// Remember it immediately, including an explicit empty (CLI) selection.
		const logins = patch.accountId === undefined ? edit.logins : { ...edit.logins, [selection.harness]: patch.accountId };
		const memoryKey = patch.useMemories === undefined ? edit.memoryKey : patch.useMemories ? selection.choice?.memoryKey : undefined;
		const switched = patch.projectId !== undefined && patch.projectId !== draft.projectId;
		setEdit({ ...edit, logins, memoryKey, draft: { ...draft, ...patch, ...(switched && { draftGrant: undefined }) } });
	};
	const submit = async () => {
		if (!ready || sending.current || renew && review?.pendingScope !== pendingScope) return;
		const attempt = pending ?? { write: mutation(edit, result, review?.generation, trigger, renew), loginKey: selection.loginKey };
		const { write } = attempt;
		sending.current = true;
		setBusy(true);
		setError("");
		try {
			// A directory can change without changing the scope. A failed preflight
			// has not dispatched a write and must not create an uncertain receipt.
			if (revokeOnly && !pending && !(await recheckCapabilities().catch(() => undefined))?.draftGrantHostId) {
				setError("Could not verify draft creation support. Refresh settings.");
				return;
			}
			if (!revokeOnly && !pausing && (draft.continueConversation || draft.useMemories || write.body.checkpointName != null || draft.draftGrant || base?.draftGrant)) {
				const fresh = await recheckCapabilities().catch(() => undefined);
				if (renew && !pendingSupported(fresh, draftGrant)) {
					setError("Pending permission changed. Review work items before saving.");
					return;
				}
				if ((!pending || renew) && (draft.draftGrant || base?.draftGrant)) {
					if (!fresh?.draftGrantHostId) {
						setError("Could not verify draft creation support. Refresh settings.");
						return;
					}
					// The refreshed query owns the lane warning and clears it when resolved.
					if (await access.recheck(fresh, pending?.write.body.draftGrant)) return;
				}
				if ((!pending || renew) && draft.draftGrant && (policyError(fresh?.agents?.find(a => a.harness === draft.harness), draft) || !await selection.recheckLogin(attempt.loginKey))) {
					setError("The login or approval policy changed. Review the agent settings before saving.");
					return;
				}
				if (write.body.checkpointName != null && !supportsFile(fresh)) {
					setError("Could not verify saved file support. Refresh the host settings.");
					return;
				}
				const agent = fresh?.agents?.find(a => a.harness === draft.harness);
				if (fresh && conversationIssue(agent, draft, conversationBase)) {
					setError("Conversation support changed. Review run context before saving.");
					return;
				}
				if (!fresh || !supported(fresh) || workspaceIssue(fresh, draft.projectId, base?.projectId) ||
					draft.useMemories && (!agent || policyError(agent, draft) || agent.memoryKey !== edit.memoryKey)) {
					setError("Could not verify the reviewed memory source and agent. Review settings before saving.");
					return;
				}
			}
			if (!revokeOnly && !pausing && (draft.continueConversation || event && !toggle) && !await selection.recheckLogin(attempt.loginKey)) {
				setError(pending ? "The login changed. Restore the reviewed login before checking this save." :
					draft.continueConversation ? "The login changed. Check the account before continuing this conversation." : "The login changed. Check the account before saving.");
				return;
			}
			if (!revokeOnly && !pausing && selection.recheckDefaults && !await selection.recheckDefaults()) {
				setError("Check the current project model and effort before saving.");
				return;
			}
			setEdit({ ...edit, pending: attempt });
			const saved = await saveAutomation(host, write, base);
			const key = ["automations", host.hostId, host.url, host.revision];
			// An idempotent replay returns the original receipt even if another
			// client has since made further changes. Never roll back a newer read.
			await cache.cancelQueries({ queryKey: key });
			cache.setQueryData<Automation>([...key, saved.id], previous =>
				previous && previous.revision >= saved.revision ? previous : { ...saved, latestRun: saved.latestRun ?? previous?.latestRun });
			void cache.invalidateQueries({ queryKey: key });
			close(saved);
		} catch (failure) {
			if (failure instanceof SaveRejected) {
				setError(failure.message);
				// The host checks PATCH receipts before revision, grant, conversation
				// compatibility and generation. A proxy rejection is still uncertain.
				const revisionConflict = write.id !== undefined && failure.code === "AUTOMATION_REVISION_CONFLICT";
				const incompatible = write.id !== undefined && failure.status === 409 && failure.code === "CONVERSATION_INCOMPATIBLE";
				const invalidGrant = failure.status === 400 && failure.code === "INVALID_DRAFT_GRANT";
				if (pending && !revisionConflict && !incompatible && !invalidGrant && failure.code !== "CHECKPOINT_CHANGED") return;
				setEdit({ ...edit, pending: undefined });
				if (revisionConflict) {
					setConflict(true);
					setComparing(true);
				}
				refresh();
				if (base) void current.refetch();
			}
		} finally {
			sending.current = false;
			setBusy(false);
		}
	};
	const staleReview = review?.pendingScope !== pendingScope || review?.generation !== undefined && review.generation !== (current.data?.checkpointGeneration ?? 0);
	const save = () => {
		const decision = reviewSave(base && !revokeOnly && !pending ? scheduleReview(current.data ?? base, draft) : undefined, pendingScope);
		if (decision) confirm(decision);
		else void submit();
	};
	const refreshSettings = () => {
		refresh();
		if (!pausing && available) selection.refresh();
		if (base) void current.refetch();
	};
	const action = busy ? "Saving…" : pending ? "Check save" : toggle ? draft.enabled ? "Resume" : "Pause"
		: base ? "Save changes" : "Create automation";
	const problem = !online ? "Host offline. Reconnect to continue." : !available ? "Editing is unavailable on this host."
		: loginChanged && pending ? "The default login changed. Restore the previous default and refresh before checking this save."
		: loginChanged ? "The default login changed. Choose an account and review the approval policy before saving."
		: pending ? error || (!pausing && selection.problem) : stale ? "Automation changed. Your edits have been kept."
		: current.error?.message ?? (error || (!pausing && selection.problem));
	const confirmMemory = reviewMemory && <Button variant="secondary" disabled={checkingCapabilities || busy || !available}
		onClick={() => {
			if (pending || toggle) {
				// Only renew consent for the same scope. Never rewrite a retry.
				setError("");
				setEdit({ ...edit, memoryKey: selection.choice?.memoryKey });
			} else change({ useMemories: true, memoryScope: source });
		}}>
		Confirm {source} memories{source === "host" && draft.projectId ? " (fallback)" : ""}
	</Button>;
	const feedback = <>
		{(pending || toggle) && !pausing && source === draft.memoryScope && confirmMemory}
		{problem && <div role="alert" className="space-x-2 rounded-md bg-warning/10 p-3 text-warning">
			{problem} {!online && reconnect && <Button variant="secondary" onClick={reconnect}>Reconnect</Button>}
			{online && (!pending || loginChanged || !selection.ready) && (stale && !toggle && !pending ? <Button variant="secondary" onClick={() => setComparing(true)}>Compare</Button>
				: (!stale || pending) && <Button variant="secondary" onClick={refreshSettings}>Refresh</Button>)}
		</div>}
		{busy ? <p role="status">Saving changes… Checking the host for confirmation.</p> : pending &&
			<p role="alert" className="rounded-md bg-warning/10 p-3 text-warning">Save unconfirmed. Check save resends the same request ID to recover the result without duplicating it.</p>}
	</>;
	const confirmation = <ConfirmDialog open={!!discard} title="Discard changes?" confirmLabel="Discard edits" cancelLabel="Keep editing"
		description={pending ? "The host may already have saved this change. Discarding loses the request ID needed to check it." :
			"The saved automation and previous runs will stay as they are."}
		onOpenChange={open => { if (!open) { discard?.resolve?.(true); setDiscard(undefined); } }}
		onConfirm={() => { discard?.resolve?.(false); close(); }} />;
	if (toggle && base) return <>
		<ConfirmDialog open title={pausing ? "Pause this automation?" : "Resume this automation?"}
			description={pausing ? pauseEffects : resumeEffects}
			busy={busy} confirmDisabled={!ready} confirmLabel={action} onConfirm={submit} onOpenChange={open => { if (!open) leave(); }}>
			<strong>{base.displayName}</strong>
			<p>{event && base.trigger ? eventSummary(base.trigger, entries) : `${describe(draft)} · ${draft.timezone}`}</p>
			{feedback}
			{!pausing && isLinear && <p>{linearFirstScan}</p>}
			{!pausing && isLinear && !trigger && (linear.continueSearch ?
				<Button variant="quiet" onClick={linear.continueSearch}>Continue checking Linear</Button> :
				<p role="alert">{linear.loading ? "Checking Linear access…" : linear.error || eventProblem}</p>)}
			{!pausing && access.issue && <p role="alert">{access.issue}</p>}
			{!pausing && base.draftGrant && <p>{draftPermission(draftGrant)}</p>}
			{!pausing && <p>{policyLabel(draft.harness, draft.approvalMode)} · {memoryLabel(draft)} · {selection.accountLabel} · {modelSummary(selection)}</p>}
			{result && <Upcoming preview={result} />}
			{!pausing && chatError && <p role="alert">{chatError}</p>}
			{!pending && preview.error && <p role="alert">{preview.error.message}</p>}
		</ConfirmDialog>
		{confirmation}
	</>;
	const latest = current.data;
	const compareReady = caps && latest && base && editable(latest) && (latest.trigger?.kind !== "event" || supportedSource(latest.trigger, entries)) && latest.revision > base.revision && !current.error;
	return <>
		<PageTopbar lead={<>
			<Button style={noDragStyle} variant="quiet" size="icon-sm" aria-label="Back" disabled={busy} onClick={leave}><ArrowLeft /></Button>
			<PageTopbarTitle>{base ? "Edit automation" : "New automation"}</PageTopbarTitle>
			<span className="hidden truncate text-xs text-muted-foreground sm:block">/ {host.label}</span>
		</>} actions={<>
			<Button variant="secondary" disabled={busy} onClick={leave}>Cancel</Button>
			<Button disabled={busy || !ready} onClick={save}>{action}</Button>
		</>} />
		<div className="@container min-h-0 flex-1 overflow-y-auto text-sm [overflow-wrap:anywhere]">
			<div className="mx-auto grid max-w-6xl items-start gap-6 p-5 @3xl:grid-cols-[minmax(0,8fr)_minmax(0,5fr)] @3xl:p-8 @5xl:gap-12">
				<div className="min-w-0 space-y-4">
					{feedback}
					<fieldset disabled={busy || !!pending} className="min-w-0 space-y-4">
						<label className={field}>Name
							<Input autoFocus className={control} placeholder="Name your automation" value={draft.displayName}
								onChange={e => change({ displayName: e.target.value })} />
						</label>
						{draft.displayName && !validName && <p role="alert">Enter a name of 1 to 120 characters.</p>}
						<label className={field}>Instructions
							<textarea className={multiline} value={draft.prompt} placeholder="What should the agent do each time?"
								onChange={e => change({ prompt: e.target.value })} />
						</label>
						{draft.prompt && (!bytes || bytes > 4096) && <p role="alert" className="text-destructive">Instructions must be 1 to 4096 bytes. Currently {bytes}.</p>}
						{options.worktree && (!base || options.workspaceUpdates) && (projects.length > 0 || draft.projectId !== "") &&
							<fieldset className="min-w-0 space-y-2">
								<legend className="font-medium">Workspace</legend>
								<div className="flex gap-2">
									{(options.standalone ? ["No repository", "Project"] : ["Project"]).map(label => <Button key={label} variant="outline"
										aria-pressed={label === "Project" ? draft.projectId !== "" : draft.projectId === ""}
										className="aria-pressed:border-ring aria-pressed:bg-interactive-active"
										onClick={() => change({ projectId: label === "Project" ? draft.projectId || null : "" })}>{label}</Button>)}
								</div>
								{draft.projectId !== "" && <SettingsOptionMenu aria-label="Choose project" triggerClassName={control}
									value={draft.projectId ?? ""} onChange={projectId => change({ projectId })} searchable
									options={projects} placeholder={draft.projectId || "Choose a project"} />}
								{workspaceError && <p role="alert" className="text-warning">{workspaceError}</p>}
							</fieldset>}
						<fieldset disabled={!available || draft.projectId === null} className="min-w-0 space-y-4">
							<h2 className="font-semibold">Agent</h2>
							<AgentFields hostId={host.hostId} projectId={draft.projectId || undefined} agent={draft} selection={selection} change={change}
								disabled={!!pending || busy || !available || draft.projectId === null}
								switchAgent={(harness, model = "", effort = "") => {
									if (sending.current || pending) return;
									setError("");
									const logins = { ...edit.logins };
									if (draft.harness && !edit.selecting) logins[draft.harness] = draft.accountId;
									setEdit({ ...edit, logins, selecting: true, draft: { ...draft, harness, model, effort, accountId: "",
										approvalMode: "", useMemories: false, memoryScope: "" } });
								}} />
							{!pending && confirmMemory}
							<fieldset className="min-w-0 space-y-3 border-t pt-4">
								<legend className="font-semibold">Run context</legend>
								<div className="flex flex-wrap gap-2" role="group" aria-label="Conversation">
									{[false, true].map(on => <Button key={String(on)} variant="outline"
										aria-pressed={draft.continueConversation === on} disabled={on && !!chatSupport.continuation}
										className="aria-pressed:border-ring aria-pressed:bg-interactive-active"
										onClick={() => change({ continueConversation: on, compactAfterSuccess: on && draft.compactAfterSuccess })}>
										{on ? "Continue" : "New conversation"}
									</Button>)}
								</div>
								<p>{draft.continueConversation ? "Resume the last successful conversation in a new workspace." :
									chatSupport.continuation || "Start a new chat every time."}</p>
								{contextProblem && <div role="alert" className="space-y-2 rounded-md bg-warning/10 p-3 text-warning">
									<p>{contextProblem.message}</p>
									{contextProblem.advice && <p>{contextProblem.advice}</p>}
									<Button variant="secondary" onClick={openComposerModelPicker}>Choose compatible agent</Button>
									{contextProblem.canReset && current.data?.continueConversation && caps && !switched && <AutomationControls context host={host}
										item={current.data} caps={caps} selection={selection} recheckCapabilities={recheckCapabilities}
										enabled={available && !stale && !current.error && !current.isFetching && !busy && !pending} />}
								</div>}
								{draft.continueConversation && <div className="flex items-center justify-between gap-3 border-b pb-3">
									<div>Compact after each run<p className="text-xs text-muted-foreground">{chatSupport.compaction || compactHelp}</p></div>
									<Switch aria-label="Compact after each run" checked={draft.compactAfterSuccess}
										disabled={busy || !!pending || !draft.compactAfterSuccess && !!chatSupport.compaction}
										onCheckedChange={compactAfterSuccess => change({ compactAfterSuccess })} />
								</div>}
								<div className="flex items-center justify-between gap-3">
									<div>Pass a saved file<p className="text-xs text-muted-foreground">Only successful runs can update this file.</p></div>
									<Switch aria-label="Pass a saved file" checked={draft.savedFile !== null} disabled={!supportsFile(options) || busy || !!pending}
										onCheckedChange={on => change({ savedFile: on ? edit.initial.savedFile ?? "" : null })} />
								</div>
								{!supportsFile(options) ? <p>{unsupportedFile}</p> : draft.savedFile !== null && <>
									<label className={field}>Saved file name
										<Input className={control} spellCheck={false} placeholder="triage.json" value={draft.savedFile}
											aria-invalid={!!fileError} onChange={e => change({ savedFile: e.target.value })} />
									</label>
									{fileError ? <p role="alert" className="text-destructive">{fileError}</p> :
										<p className="rounded-md bg-interactive-active p-3">{filePolicy(draft.savedFile, options.checkpointMaxBytes)}</p>}
								</>}
								<p className="text-xs text-muted-foreground">{reportsPolicy}</p>
								<p className="text-xs text-muted-foreground">{memoryLabel(draft)} · Manage under Agent</p>
								{draft.continueConversation && <p className="text-xs text-muted-foreground">{memoryHistory}</p>}
								<p className="rounded-md bg-interactive-active p-3">{disposable}</p>
							</fieldset>
							<DraftSettings caps={options} owner={draft.projectId} grant={draftGrant} access={access}
								disabled={!!pending || busy || !available || draft.projectId === null} agent={draft.harness} recipient={recipient} policy={policyLabel(draft.harness, draft.approvalMode)}
								model={selection.model?.id || selection.modelId} effort={selection.effort || selection.model?.defaultEffort}
								change={draftGrant => change({ draftGrant })} />
							{base?.draftGrant?.markPending && !draftGrant?.markPending && <p role="status">{revokePending}</p>}
						</fieldset>
						<fieldset className="min-w-0 space-y-4 border-t pt-4">
							{(!!entries.length || event || !!draft.subscription) && <TriggerFields draft={draft} change={change} caps={options}
								entries={entries} picker={picker} linear={linear} source={entry?.source} />}
							{online && (catalog.isError || catalog.isSuccess && (!entries.length || lostSource || event && draft.subscription?.scope && !sourceAvailable)) && <p className="text-xs text-muted-foreground">
								{!event && "Task completion events unavailable on this host."} <Button variant="quiet" onClick={() => void catalog.refetch()}>Check connection</Button>
							</p>}
							{event && entry?.health.failure && <p className="text-warning">{isLinear ? linearGuidance(entry.health) : "Check failed · " + entry.health.failure}</p>}
							{eventProblem && <p role="alert" className="text-warning">{eventProblem}</p>}
							{event ? trigger && entry && canTest &&
								<EventTest test={test} trigger={trigger} source={entry.source} />
								: <ScheduleFields draft={draft} change={change} caps={options} preview={result}
									error={fileError || access.issue || contextProblem ? undefined : invalid || preview.error?.message} />}
						</fieldset>
						<div className="flex items-center justify-between gap-2">
							<div>Keep paused<p className="text-xs text-muted-foreground">Run only after you resume.</p></div>
							<Switch aria-label="Keep paused" disabled={!available} checked={!draft.enabled} onCheckedChange={paused => change({ enabled: !paused })} />
						</div>
					</fieldset>
				</div>
				<aside className="min-w-0 space-y-5 rounded-xl border border-border bg-muted/50 p-5 @3xl:sticky @3xl:top-6">
					<div aria-live="polite" className="space-y-3 border-b pb-4">
						<p className="text-xs text-muted-foreground sm:hidden">{host.label}</p>
						{event && (trigger && !eventProblem ? <EventCard linearSummary={linear.summary} workflow={picker.selected?.label} resource={entry?.source.resource} trigger={trigger} enabled={draft.enabled}
							status={!draft.enabled ? "Polling paused" : isLinear ? "Baseline on activation" : "Listening after activation"} /> : <p className="text-warning">{eventProblem}</p>)}
						{!event && <>
							<h2 className="font-semibold">{draft.enabled ? "Upcoming runs" : "Schedule preview · Paused"}</h2>
							{result ? <><Upcoming preview={result} /><p className="text-xs text-muted-foreground">{result.timezone} · {draft.repeat}</p></>
								: invalid || preview.error ? <p className="text-warning">Review the settings to see upcoming runs.</p>
									: <p className="text-muted-foreground">{preview.isFetching ? "Checking schedule…" : "Preview unavailable"}</p>}
							{preview.error && <Button variant="secondary" disabled={!preview.isEnabled} onClick={() => void preview.refetch()}>Retry preview</Button>}
						</>}
					</div>
					<AgentSummary modelLabel={modelSummary(selection)} switched={switched} reviewingMemory={reviewMemory}
						agent={{ ...draft, trigger, draftGrant, memoryScope: draft.useMemories ? source : draft.memoryScope,
							checkpointName: !fileError && draft.savedFile || undefined,
							checkpoint: current.data?.checkpoint, checkpointGeneration: current.data?.checkpointGeneration }}
						invalidFile={!!fileError} invalidTrigger={event && !trigger} source={chatSource.data} conversationReset={!base?.continueConversation}
						fileReset={!base || draft.savedFile !== edit.initial.savedFile}
						account={selection.accountLabel} projectId={draft.projectId ?? "Choose a project"}
						repositories={result?.repositories} instructions={instructions} />
					{base && <div aria-live="polite" className="space-y-2 border-t pt-4">
						<h2 className="font-semibold">Changes for future runs</h2>
						{!summary.length && <p className="text-muted-foreground">No changes yet</p>}
						{summary.map(line => <p key={line} className="flex gap-2 text-xs"><Pencil className="size-4 shrink-0" />{line}</p>)}
						<p className="text-xs text-muted-foreground">Existing runs keep their original settings.</p>
					</div>}
				</aside>
			</div>
		</div>
		{confirmation}
		{review && <ConfirmDialog open title={review.title} confirmLabel={review.action}
			description={review.description}
			confirmDisabled={!ready || staleReview} onOpenChange={open => { if (!open) confirm(undefined); }} onConfirm={() => { confirm(undefined); void submit(); }}>
			{staleReview &&
				<p role="alert">{review.pendingScope ? "Settings changed. Close and review the grant again." : "Run context changed. Close and review the latest checkpoint."}</p>}
			{review.pendingScope && draftGrant && <div className="space-y-2 [overflow-wrap:anywhere]">
				<strong>AO agent · {recipient}</strong>
				<p>Tool approval policy · {policyLabel(draft.harness, draft.approvalMode)}</p>
				<p>Destination · {pendingDestination(draftGrant, caps?.workspaceProjects, access.options)}</p>
				<p>{pendingLimits(draftGrant)}</p>
				<strong>{planningSettings(draftGrant.lead)}</strong>
				<p>{downstream}</p>
				<p className="rounded-md bg-warning/10 p-3 text-warning">{pickupWarning}</p>
				<p>{pendingHelp} {pendingEffect}</p>
			</div>}
			{review.switched && <p>Current · {base?.projectId || "No repository"}</p>}
			<p>Next run · {draft.projectId || "No repository"}</p>
			{!review.pendingScope && <p>{draftPermission(draftGrant)}</p>}
			<p>{conversationLabel(draft)}</p>
			{review.warning && <p>{review.warning}</p>}
			{draft.projectId && !event && <Repositories project={draft.projectId} rows={result?.repositories} />}
			<p>{!review.pendingScope && selection.accountLabel + " · "}{modelSummary(selection)}</p>
			<p>{!review.pendingScope && policyLabel(draft.harness, draft.approvalMode) + " · "}{memoryLabel(draft)}</p>
			{summary.filter(line => /^(Memories|Approval policy)/.test(line)).map(line => <p key={line}>{line}</p>)}
		</ConfirmDialog>}
		{base && comparing && <ConfirmDialog open title="Automation changed" confirmLabel="Apply my edits to latest" cancelLabel="Keep editing"
			description="Compare both versions. Applying your edits replaces the fields you changed. Review the result before saving."
			confirmDisabled={!compareReady || !available} onOpenChange={setComparing} onConfirm={() => {
				if (!compareReady || !caps || !latest) return;
				setEdit(rebase(edit, latest, caps));
				setComparing(false);
				setConflict(false);
				setError("");
			}}>
			{compareReady && caps && latest ? <Comparison entries={entries} label={`Current on host · v${latest.revision}`} draft={startEditing(caps, latest).draft} />
				: <Button variant="secondary" disabled={current.isFetching || !online} onClick={() => void current.refetch()}>Refresh host version</Button>}
			<Comparison entries={entries} label={`Your edits · based on v${base.revision}`} draft={draft} />
		</ConfirmDialog>}
	</>;
}
