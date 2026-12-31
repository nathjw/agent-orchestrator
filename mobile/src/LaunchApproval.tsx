import { useState } from "react";
import { getAgentIdentity } from "../../packages/product-ui/src/agents";
import { ApprovalField } from "./ApprovalField";
import { ApprovalSelector, type PolicyChoice } from "./ApprovalPolicy";
import type { ApprovalPick, LaunchPolicy } from "./launchPolicy";
import { ReadState } from "./Status";

export function LaunchApproval({ policy, recipient, model, available, settingsError, change, refresh, scheduled }: {
	scheduled?: boolean; policy: LaunchPolicy; recipient: string; model?: string; available: boolean; settingsError?: string;
	change: (pick?: ApprovalPick) => void; refresh?: () => void;
}) {
	const { harness, copy, modes, effective, pick, native, legacy, inherited } = policy;
	const [candidate, select] = useState<ApprovalPick>();
	const chosen = candidate?.harness === harness && modes.includes(candidate.mode) ? candidate.mode : effective;
	const issue = settingsError || policy.issue;
	const choices: PolicyChoice[] = (native && !pick ? [] : modes).map(mode => ({ mode, value: mode, ...copy[mode] }));
	if (inherited) {
		choices.unshift({ mode: inherited, value: "inherit", label: policy.defaultLabel, description: copy[inherited].description });
	}
	return <ApprovalField anchor="Approval policy" recipient={recipient + " · " + getAgentIdentity(harness).label}
		model={model} value={policy.summary} dismissed={() => select(undefined)}
		actions={scheduled ? close => <>
			<button className="secondary" onClick={close}>Cancel</button>
			<button disabled={!chosen || policy.checking} onClick={() => {
				if (chosen) change({ harness, mode: chosen });
				close();
			}}>{chosen === "default" ? "Use full access" : chosen === "bypass-permissions" ? "Use bypass" : "Done"}</button>
		</> : undefined}>
		{close => <>
			{!issue && policy.checking && (available ? <ReadState label="Loading policies…" /> :
				<p role="status">Connect to the host and choose an installed agent to check policies.</p>)}
			{scheduled && <p>Only policies that run without human approval are available. Your choice applies to each future run. Work-item permissions are separate.</p>}
			{choices.length > 0 && <ApprovalSelector harness={harness} choices={choices} disabled={false}
				selected={scheduled ? chosen : effective && (pick ? pick.mode : "inherit")}
				choose={choice => {
					if (scheduled) return select({ harness, mode: choice.mode });
					change(choice.value === "inherit" ? undefined : { harness, mode: choice.mode });
					close();
				}} />}
			{scheduled && (chosen === "default" || chosen === "bypass-permissions") &&
				<p className="hint">This gives {getAgentIdentity(harness).label} broad access on each future run. Review the instructions and workspace first.</p>}
			{issue && (!scheduled || !chosen) && <p role="status">{issue}</p>}
			{legacy ? <p>Update the host to choose an override.</p> : native ? <p>This agent only uses its own permissions.</p> :
				!scheduled && !!modes.length && <p>Applies to this launch only.</p>}
			{issue && refresh && (!scheduled || !modes.length) && <button className="secondary" onClick={refresh}>Retry</button>}
		</>}
	</ApprovalField>;
}
