import { getAgentIdentity } from "../../packages/product-ui/src/agents";
import { ApprovalField } from "./ApprovalField";
import { ApprovalSelector, type PolicyChoice } from "./ApprovalPolicy";
import type { ApprovalPick, LaunchPolicy } from "./launchPolicy";

export function LaunchApproval({ policy, recipient, model, change, refresh }: {
	policy: LaunchPolicy; recipient: string; model?: string; change: (pick?: ApprovalPick) => void; refresh: () => void;
}) {
	const { harness, copy, modes, effective, pick, issue, native, legacy, inherited } = policy;
	const choices: PolicyChoice[] = (native && !pick ? [] : modes).map(mode => ({ mode, value: mode, ...copy[mode] }));
	if (inherited) {
		choices.unshift({ mode: inherited, value: "inherit", label: policy.defaultLabel, description: copy[inherited].description });
	}
	return <ApprovalField anchor="Approval policy" recipient={recipient + " · " + getAgentIdentity(harness).label}
		model={model} value={policy.summary}>
		{close => <>
			{choices.length > 0 && <ApprovalSelector harness={harness} choices={choices} disabled={false}
				selected={effective && (pick ? pick.mode : "inherit")}
				choose={choice => {
					change(choice.value === "inherit" ? undefined : { harness, mode: choice.mode });
					close();
				}} />}
			{issue && <p role="status">{issue}</p>}
			{legacy ? <p>Update the host to choose an override.</p> : native ? <p>This agent only uses its own permissions.</p> :
				!!modes.length && <p>Applies to this launch only.</p>}
			{issue && <button className="secondary" onClick={refresh}>Retry</button>}
		</>}
	</ApprovalField>;
}
