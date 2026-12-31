import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { Hand, PencilLine, ShieldAlert, ShieldCheck } from "../../frontend/src/renderer/components/app-icons";
import { approvalCopyFor, approvalOrder, permissionLook, type ApprovalMode } from "../../packages/product-ui/src/approval";
import { CheckIcon } from "../../packages/product-ui/src/icons";
import { HostError, type Conversation, type FileScope, type PairedClient, type PolicyCatalog, type Session } from "./client";
import { acceptsMessages, chatWrite, checkDestination } from "./conversation";
import { useWriteState } from "./discovery";
import { useChatMenu } from "./Header";
import { portable, ProjectPolicy, type SavedPolicy } from "./ProjectPolicy";
import { Sheet } from "./Surface";
import { DelayedNotice } from "./Status";

export interface PolicyChoice {
	value: string;
	mode: ApprovalMode;
	look?: ApprovalMode;
	label: string;
	description: string;
	disabled?: string;
}

// Launch and queue forms supply their own choices and local selection.
// Only the live menu below knows about controllers, revisions or writes.
export function ApprovalSelector({ harness, choices, selected, choose, disabled, projectAction }: {
	harness: string; choices: PolicyChoice[]; selected?: string; choose: (choice: PolicyChoice) => void;
	disabled: boolean; projectAction?: ReactNode;
}) {
	const name = useId();
	return <>
		<div className="policy-options" role="radiogroup" aria-label="Approval policy">
			{choices.map(choice => {
				const look = choice.look ?? permissionLook(harness, choice.mode);
				const warning = look === "bypass-permissions";
				const Icon = warning ? ShieldAlert : look === "auto" ? ShieldCheck : look === "default" ? Hand : PencilLine;
				return <label key={choice.value} className={warning ? "warning" : undefined}>
					<input type="radio" name={name} value={choice.value} checked={choice.value === selected}
						disabled={disabled || !!choice.disabled} onChange={() => choose(choice)} />
					<Icon aria-hidden="true" />
					<span>{choice.label}<small>{choice.description}</small>{choice.disabled && <small>{choice.disabled}</small>}</span>
					{selected === choice.value && <CheckIcon aria-hidden="true" />}
				</label>;
			})}
		</div>
		{projectAction && <div className="policy-project">{projectAction}</div>}
	</>;
}

const desktopRecovery = "Confirm permissions in Desktop before sending. Then refresh this policy.";
function needsDesktop(error: unknown) {
	return error instanceof HostError && error.body?.code === "CHAT_APPROVAL_UNCONFIRMED";
}

function known(mode?: string): mode is ApprovalMode {
	return approvalOrder.some(value => mode === value);
}

export function livePolicy(body: PolicyCatalog, chat: Conversation, row: Session) {
	const policy = body.approvalPolicy;
	if (!policy || policy.sessionId !== row.id || policy.conversationId !== chat.conversationId ||
		policy.activeBranchId !== chat.activeBranchId || policy.harness !== row.harness ||
		!Array.isArray(body.options) || body.options.length > 1 || !Array.isArray(policy.approvalModes) ||
		!policy.approvalModes.every(known) || !/^[a-f0-9]{64}$/.test(policy.revision) ||
		typeof policy.providerBusy !== "boolean") throw new Error();
	const { approvalModeLimits: limits, approvalModes, approvalMode, harness, revision } = policy;
	const copy = approvalCopyFor(harness);
	const option = body.options[0];
	const choices: PolicyChoice[] = [];
	if (option) {
		if (option.id !== "mode" || option.type !== "select" || !option.choices?.length) throw new Error();
		for (const { value, name, description, permissionMode: mode } of option.choices) {
			if (!known(mode) || !approvalModes.includes(mode) || !value || choices.some(c => c.value === value)) throw new Error();
			choices.push({ value, mode, label: name?.trim() && name.toLowerCase() !== "default" ? name : copy[mode].label,
				description: description || copy[mode].description });
		}
	}
	for (const mode of approvalOrder) {
		if ((!option && approvalModes.includes(mode)) || (limits?.unavailable.includes(mode) && !choices.some(c => c.mode === mode)))
			choices.push({ ...copy[mode], mode, value: mode });
	}
	for (const choice of choices) {
		if (limits?.unavailable.includes(choice.mode)) choice.disabled = "Unavailable for " + (limits.model || "this model");
	}
	const current = choices.find(c => !c.disabled && c.value === (option ? option.currentValue : approvalMode) && c.mode === approvalMode);
	const confirmationRequired = limits?.confirmationRequired === true;
	const reason = !choices.length ? "This agent doesn’t offer approval policy changes." :
		!current ? "The agent hasn’t confirmed an approval policy." :
		policy.providerBusy ? "Wait for the current turn to finish before changing this agent’s policy." :
		!confirmationRequired && choices.filter(c => !c.disabled).length < 2 ? "This agent offers only one policy." : "";
	const note = known(limits?.requested) && current ?
		copy[limits.requested].label + " is unavailable for " + (limits.model || "this model") +
			(confirmationRequired ? ". Confirm a policy before sending." : ". Using " + current.label + ".") :
		harness === "claude-code" && !option && !approvalModes.includes("default") && current ?
			"This agent can’t reset to its own permissions without a provider permission selector." : "";
	const saved = policy.project;
	const project = saved && !chat.settings?.planMode && row.projectId && row.projectId !== "__standalone__" && saved.projectId === row.projectId &&
		saved.name?.trim() && /^[a-f0-9]{64}$/.test(saved.revision) &&
		[saved.shared, saved.worker, saved.orchestrator].every(value => value === undefined || known(value))
		? saved as SavedPolicy : undefined;
	return { project, busy: policy.providerBusy, current: confirmationRequired ? undefined : current, confirmationRequired, choices, reason, note, revision, provider: !!option, harness };
}

type View = ReturnType<typeof livePolicy>;
type Props = {
	client?: PairedClient; scope: FileScope; chat: Conversation; row: Session; lead: Session;
	stale: boolean; closed: boolean;
};

export function ApprovalMenu({ client, scope, chat, row, lead, closed, stale }: Props) {
	const menu = useChatMenu(true);
	const readiness = useWriteState(client);
	const reason = row.taskType === "pr_review" ? "Reviewer permissions are fixed." :
		readiness === "offline" ? "Offline. Reconnect to check the policy." :
		chat.controller === "hibernated" ? "Check again after the agent wakes." :
		!["ready", "busy"].includes(chat.controller) ? "Waiting for the agent to connect." :
		closed || !acceptsMessages(chat) ? "This conversation is read-only." :
		stale || chat.harness && chat.harness !== row.harness ? "Refresh this conversation first." : "";
	const [open, show] = useState(false);
	const [view, confirm] = useState<View>();
	const [draft, select] = useState<{ choice: PolicyChoice; revision: string; client: PairedClient }>();
	const [notice, report] = useState("");
	const [saving, save] = useState(false);
	const [retry, refresh] = useState(0);
	const pending = useRef(false);
	const reading = useRef<AbortController>(undefined);
	const uncertain = useRef(false);
	const focus = useRef<HTMLElement>(undefined);
	const visible = open || !!menu.target;
	const sessionId = row.id;
	const lifetime = useRef<AbortController>(undefined);
	const observed = useRef<PairedClient>(undefined);
	const read = async (api: PairedClient, signal: AbortSignal) =>
		livePolicy((await api.read("listSessionConversationConfigOptions", { sessionId }, signal)).body, chat, row);

	useEffect(() => {
		const controller = new AbortController();
		lifetime.current = controller;
		observed.current = client;
		pending.current = false;
		save(false);
		confirm(undefined);
		report("");
		if (!visible) select(undefined);
		return () => controller.abort();
	}, [visible, client, sessionId, row.harness, scope.instance, scope.project, chat.conversationId, chat.activeBranchId]);

	useEffect(() => {
		if (!open || !client || !view?.project || !scope.project) return;
		return client.subscribe(change => {
			if (!pending.current && (!change || change.projectId === scope.project && !change.sessionId))
				refresh(n => n + 1);
		});
	}, [open, client, scope.project, view?.project]);

	useEffect(() => {
		if (!visible || !client || reason || pending.current) return;
		const controller = new AbortController();
		reading.current = controller;
		const signal = controller.signal;
		void read(client, signal).then(current => {
			if (signal.aborted || pending.current) return;
			confirm(current);
			report(previous => previous === desktopRecovery ? "" : previous);
			if (uncertain.current) {
				report("Previous change unconfirmed. Check the current policy before trying again.");
				uncertain.current = false;
				select(undefined);
			}
		}).catch(error => {
			if (signal.aborted || pending.current) return;
			confirm(undefined);
			report(needsDesktop(error) ? desktopRecovery : error instanceof HostError && error.unsupported ? "Update this host to change approval policy." :
				"Couldn’t confirm the policy. Refresh to check again.");
		});
		return () => controller.abort();
	}, [visible, client, sessionId, row.harness, scope.instance, scope.project, chat.conversationId, chat.activeBranchId, reason, retry, chat.settings?.planMode, chat.settings?.model, chat.settings?.approvalMode, chat.controller, chat.capabilities?.includes("config_options")]);

	const changed = draft && (draft.revision !== view?.revision || draft.client !== client ||
		!view?.choices.some(c => !c.disabled && c.value === draft.choice.value && c.mode === draft.choice.mode));
	const disabled = saving || !!reason || !!view?.reason || readiness !== "ready" || observed.current !== client;
	const canApply = !disabled && !changed && view && draft && draft.choice.value !== view.current?.value;
	const close = () => { if (!pending.current) show(false); };
	const staged = !!draft && (!!changed || draft.choice.value !== view?.current?.value);
	const project = view?.project;
	const host = menu.host;
	const projectDisabled = saving || !!reason || readiness !== "ready" || observed.current !== client || !!view?.busy;

	async function remember(remembering: boolean): Promise<"review" | void> {
		if (projectDisabled || staged || pending.current || !client || !view?.current || !project ||
			host?.handle !== client.scope.handle || scope.project !== project.projectId) return;
		const signal = lifetime.current!.signal;
		const guard = client.guard(scope.project, [sessionId, lead.id]);
		const mode = view.current.mode;
		const operation = remembering ? "setProjectPermissions" : "forgetProjectPermissions";
		reading.current?.abort();
		pending.current = true;
		save(true);
		report("");
		let problem = "";
		let posted = false;
		try {
			const latest = await checkDestination(client, scope, signal, chat, lead, row);
			const now = await read(client, signal);
			if (!acceptsMessages(latest) || latest.controller === "hibernated" || latest.harness !== chat.harness ||
				now.revision !== view.revision || now.current?.mode !== mode || now.project?.revision !== project.revision || now.busy)
				throw new Error();
			await client.write(operation, { sessionId, projectId: project.projectId, revision: project.revision,
				approvalRevision: view.revision, permissions: mode, sourceHarness: view.harness }, guard, signal, () => { posted = true; });
		} catch (error) {
			problem = error instanceof HostError && [401, 403].includes(error.status) ? "The host declined the project change." :
				!(error instanceof HostError) || error.status === 409 || error.failure === "STALE" ?
					"Chat or project settings changed. Review the current defaults and confirm again." : "Project change unconfirmed.";
		} finally {
			guard.dispose();
		}
		// Always read back, even after a lost response. No project outcome
		// can resubmit or roll back a separate chat Apply.
		try {
			const current = await read(client, signal);
			if (signal.aborted) return;
			confirm(current);
			const stored = current.project;
			const matches = stored && !stored.worker && !stored.orchestrator &&
				stored.shared === (remembering ? portable(view.harness, mode) : undefined);
			if (stored && stored.revision !== project.revision && (!posted || !matches)) {
				report("Project settings changed. Review the updated defaults.");
				return "review";
			}
			report(matches && posted ? remembering ? "Project policy saved." : "Project policy cleared." :
				problem || "Project policy changed. Review the current defaults.");
		} catch {
			if (!signal.aborted) {
				confirm(undefined);
				report("Project change unconfirmed. Refresh to check the saved policy.");
			}
		} finally {
			if (!signal.aborted) {
				save(false);
				client.invalidate({ type: "project_updated", projectId: project.projectId, sessionId: "", seq: "" });
				pending.current = false;
			}
		}
	}

	async function apply() {
		if (!canApply || !client || !view || !draft || pending.current) return;
		const signal = lifetime.current!.signal;
		const guard = client.guard(scope.project, [sessionId, lead.id]);
		const operation = view.provider ? "setSessionConversationConfigOption" : "setSessionConversationTurnSettings";
		const approvalRevision = view.revision;
		const posted = () => { uncertain.current = true; };
		reading.current?.abort();
		pending.current = true;
		save(true);
		report("");
		let problem = "";
		let blocked = false;
		try {
			await chatWrite(client, scope, lead, signal, guard, operation, async checked => {
				const latest = await checkDestination(client, scope, signal, chat, lead, row);
				if (latest.harness !== chat.harness || latest.controller === "hibernated" || !acceptsMessages(latest) ||
					latest.capabilities?.includes("config_options") !== chat.capabilities?.includes("config_options")) throw new Error();
				if (view.provider) await client.write("setSessionConversationConfigOption", { sessionId, configId: "mode",
					body: { approvalRevision, value: draft.choice.value } }, checked, signal, posted);
				else await client.write("setSessionConversationTurnSettings", { sessionId,
					body: { approvalRevision, approvalMode: draft.choice.mode } }, checked, signal, posted);
			});
		} catch (error) {
			blocked = needsDesktop(error);
			problem = blocked ? desktopRecovery : !uncertain.current || error instanceof HostError && (error.status === 409 || error.failure === "STALE") ?
				"Settings or recipient changed. Review your choice." : error instanceof HostError && error.status >= 400 && error.status < 500 ?
					"The host declined this change." : "Change unconfirmed.";
		} finally {
			guard.dispose();
		}
		if (signal.aborted) return;
		if (client.signal.aborted) {
			pending.current = false;
			save(false);
			return;
		}
		try {
			const current = await read(client, signal);
			if (signal.aborted) return;
			confirm(current);
			uncertain.current = false;
			if (problem || current.confirmationRequired || current.current?.value !== draft.choice.value || current.provider !== view.provider)
				report(problem || (current.confirmationRequired ? "Change unconfirmed." : "The agent confirmed a different policy."));
			else show(false);
		} catch (error) {
			if (!signal.aborted) {
				confirm(undefined);
				if (blocked || needsDesktop(error)) {
					uncertain.current = false;
					report(desktopRecovery);
				} else report("Change unconfirmed. Refresh to check the current policy.");
			}
		} finally {
			if (!signal.aborted) {
				select(undefined);
				save(false);
				client.invalidate();
				pending.current = false;
			}
		}
	}

	const effect = view?.provider ? "Changes this agent’s permissions immediately." :
		"Applies from the next turn, including a queued reply. A running turn keeps its policy.";
	const status = reason || (!saving && (notice || view?.reason ||
		(changed && "Settings changed. Review your choice of " + draft.choice.label + " and select again.")));
	const progress = status ? undefined : saving ? "Saving policy…" : !view ? "Loading policies…" :
		readiness !== "ready" ? "Checking connection…" : undefined;

	return <>
		{menu.target && createPortal(<button className="ghost model-action" onClick={() => {
			focus.current = menu.reply;
			menu.close?.();
			show(true);
		}}><ShieldCheck /><span>Approval policy</span><small>{reason || view?.current?.label || view?.reason || notice ||
			(view?.confirmationRequired ? "Confirmation required" : <DelayedNotice>Loading…</DelayedNotice>)}</small></button>, menu.target)}
		{open && <Sheet small title="Approval policy" progress={progress} close={close} returnFocus={focus.current} dismissDisabled={saving}
			actions={<div className="model-actions policy-actions">
				<button className="secondary" onClick={close} disabled={saving}>Cancel</button>
				<button disabled={!canApply} onClick={apply}>Apply</button>
			</div>}>
			{view && !reason && <>
				{view.current && <p>Applied · <bdi>{view.current.label}</bdi>
					{view.project && !view.reason && <small className="policy-effect">{effect}</small>}</p>}
				{view.note && <p>{view.note}</p>}
				<ApprovalSelector harness={view.harness} choices={view.choices} disabled={disabled}
					selected={changed ? undefined : draft?.choice.value ?? view.current?.value}
					projectAction={project && view.current && host && client && host.handle === client.scope.handle &&
						project.projectId === scope.project && <ProjectPolicy
							key={JSON.stringify([...client.key(sessionId, view.revision), client.continuity, row.kind, host.address, host.label])}
							{...{ project, host, staged }} pending={saving} orchestrator={row.kind === "orchestrator"} harness={view.harness}
							mode={view.current.mode} disabled={projectDisabled} change={remember} />}
					choose={choice => { if (client) { report(""); select({ choice, revision: view.revision, client }); } }} />
				{!view.reason && (!view.project || !view.current) && <p>{effect}</p>}
			</>}
			{status && <p role="status">{status}</p>}
			{!reason && ((!view && notice) || (view && !view.current)) && <button className="secondary" onClick={() => { report(""); refresh(retry + 1); }}>Retry</button>}
		</Sheet>}
	</>;
}
