import { getAgentIdentity } from "../../packages/product-ui/src/agents";
import type { ApprovalMode } from "../../packages/product-ui/src/approval";
import { ApprovalField } from "./ApprovalField";
import { ApprovalSelector } from "./ApprovalPolicy";
import type { PairedClient } from "./client";
import { useLaunchModes } from "./launchPolicy";
import { rolePolicy } from "./queuePolicy";
import { ReadState } from "./Status";
import { known } from "./workSettings";

interface Props {
	client?: PairedClient;
	project: string;
	name: string;
	harness: string;
	model?: string;
	value?: string;
	reviewer?: boolean;
	task?: boolean;
	inherited?: boolean;
	reselect?: boolean;
	change: (value: ApprovalMode) => void;
}

export function QueueApproval(props: Props) {
	const { name, harness, value, reviewer, reselect } = props;
	const policy = rolePolicy(harness, value, reviewer);
	const agent = getAgentIdentity(harness).label;
	const title = name + " · " + agent;
	if (policy.fixed || !known(harness))
		return <small className="wide-choice">Approval policy · {title} · {policy.summary}</small>;
	const summary = props.inherited ? "Project default · " + policy.summary : policy.summary;
	return <ApprovalField anchor={name + " approval policy"} recipient={title} model={props.model}
		showRole={name !== "Lead"} value={reselect ? "Choose again for " + agent : summary}>
		{close => <RoleOptions {...props} policy={policy} change={mode => { props.change(mode); close(); }} />}
	</ApprovalField>;
}

// Scope discovery to the open role, even in a catalogue of 100 presets.
function RoleOptions({ inherited, client, project, harness, model, value, reviewer, task, reselect, change, policy }: Props & {
	policy: ReturnType<typeof rolePolicy>;
}) {
	const { offer, checking, refresh } = useLaunchModes(client, project, harness, undefined, model);
	if (client && checking) return <ReadState label="Loading policies…" />;
	const reason = !client ? "Offline. Reconnect to check policies." :
		!offer || offer.pending ? "Approval policy still unconfirmed. Refresh settings." :
		offer.error || (offer.legacy ? "Update this host to check available policies." : "");
	if (reason) return <>
		<p role="status">{reason}</p>
		{client && (offer?.error || offer?.pending) && <button className="secondary" onClick={refresh}>Retry</button>}
	</>;
	const available = offer?.modes ?? [];
	const invalid = reselect || value !== undefined && !available.some(m => m === value);
	const readOnlyCodex = reviewer && harness === "codex" && (value === undefined || value === "default");
	return <>
		{inherited && !invalid && <p>Project default · {policy.summary}</p>}
		{invalid && <p role="status">Choose a supported policy for this agent. The prior choice is kept until you select one.</p>}
		{readOnlyCodex && <p>Reviewer default runs read-only. Choosing Bypass permissions grants full access.</p>}
		<ApprovalSelector harness={harness} disabled={false} selected={invalid ? undefined : policy.selected}
			choices={policy.choices.map(choice => available.includes(choice.mode) ? choice :
				{ ...choice, disabled: "Unavailable for this agent on this host" })}
			choose={choice => change(choice.mode)} />
		<small>{task ? "Only this reviewer on this task." : "Only this role on this item. Save to apply."}</small>
	</>;
}
