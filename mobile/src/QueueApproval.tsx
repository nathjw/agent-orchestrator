import { useRef, useState } from "react";
import { getAgentIdentity } from "../../packages/product-ui/src/agents";
import type { ApprovalMode } from "../../packages/product-ui/src/approval";
import { ChevronIcon } from "../../packages/product-ui/src/icons";
import { ApprovalSelector } from "./ApprovalPolicy";
import type { PairedClient } from "./client";
import { useLaunchModes } from "./launchPolicy";
import { rolePolicy } from "./queuePolicy";
import { Sheet } from "./Surface";
import { known } from "./workSettings";

interface Props {
	client?: PairedClient;
	project: string;
	name: string;
	harness: string;
	model?: string;
	value?: string;
	reviewer?: boolean;
	reselect?: boolean;
	change: (value: ApprovalMode) => void;
}

export function QueueApproval(props: Props) {
	const { name, harness, value, reviewer, reselect } = props;
	const [open, show] = useState(false);
	const trigger = useRef<HTMLButtonElement>(null);
	const policy = rolePolicy(harness, value, reviewer);
	const agent = getAgentIdentity(harness).label;
	const title = name + " · " + agent;
	if (policy.fixed || !known(harness))
		return <small className="wide-choice">Approval policy · {title} · {policy.summary}</small>;
	return <div className="wide-choice" data-anchor={name + " approval policy"}>
		<button ref={trigger} className="ghost setting-summary" aria-haspopup="dialog" onClick={() => show(true)}>
			<span>Approval policy<small><bdi>{title}</bdi> · {reselect ? "Choose again for " + agent : policy.summary}</small></span>
			<ChevronIcon direction="right" />
		</button>
		{open && <Sheet small title="Approval policy" close={() => show(false)} returnFocus={trigger.current ?? undefined}>
			<p className="policy-recipient"><bdi>{title}</bdi>{props.model && <> · <bdi>{props.model}</bdi></>}</p>
			<RoleOptions {...props} policy={policy} change={mode => { props.change(mode); show(false); }} />
		</Sheet>}
	</div>;
}

// Scope discovery to the open role, even in a catalogue of 100 presets.
function RoleOptions({ client, project, harness, model, value, reviewer, reselect, change, policy }: Props & {
	policy: ReturnType<typeof rolePolicy>;
}) {
	const { offer, refresh } = useLaunchModes(client, project, harness, undefined, model);
	const reason = !client ? "Offline. Reconnect to check policies." :
		!offer || offer.pending ? "Waiting for the agent to confirm policies." :
		offer.error || (offer.legacy ? "Update this host to check available policies." : "");
	if (reason) return <>
		<p role="status">{reason}</p>
		{client && (offer?.error || (offer?.pending ?? 0) >= 10) && <button className="secondary" onClick={refresh}>Retry</button>}
	</>;
	const available = offer?.modes ?? [];
	const invalid = reselect || value !== undefined && !available.some(m => m === value);
	const readOnlyCodex = reviewer && harness === "codex" && (value === undefined || value === "default");
	return <>
		{invalid && <p role="status">Choose a supported policy for this agent. The prior choice is kept until you select one.</p>}
		{readOnlyCodex && <p>Reviewer default runs read-only. Choosing Bypass permissions grants full access.</p>}
		<ApprovalSelector harness={harness} disabled={false} selected={invalid ? undefined : policy.selected}
			choices={policy.choices.map(choice => available.includes(choice.mode) ? choice :
				{ ...choice, disabled: "Unavailable for this agent on this host" })}
			choose={choice => change(choice.mode)} />
		<small>Only this role on this item. Save to apply.</small>
	</>;
}
