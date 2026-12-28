import { useRef, useState } from "react";
import { getAgentIdentity } from "../../packages/product-ui/src/agents";
import { ChevronIcon } from "../../packages/product-ui/src/icons";
import { ApprovalSelector, type PolicyChoice } from "./ApprovalPolicy";
import type { ApprovalPick, LaunchPolicy } from "./launchPolicy";
import { Sheet } from "./Surface";

export function LaunchApproval({ policy, recipient, change, refresh }: {
	policy: LaunchPolicy; recipient: string; change: (pick?: ApprovalPick) => void; refresh: () => void;
}) {
	const [open, show] = useState(false);
	const trigger = useRef<HTMLButtonElement>(null);
	const { harness, copy, modes, effective, pick, issue, native, legacy, inherited } = policy;
	const choices: PolicyChoice[] = (native && !pick ? [] : modes).map(mode => ({ mode, value: mode, ...copy[mode] }));
	if (inherited) {
		choices.unshift({ mode: inherited, value: "inherit", label: policy.defaultLabel, description: copy[inherited].description });
	}
	return <div className="wide-choice" data-anchor="Approval policy">
		<button ref={trigger} className="ghost setting-summary" aria-haspopup="dialog" onClick={() => show(true)}>
			<span>Approval policy<small>{policy.summary}</small></span><ChevronIcon direction="right" />
		</button>
		{open && <Sheet small title="Approval policy" close={() => show(false)} returnFocus={trigger.current ?? undefined}>
			<p className="policy-recipient">{recipient} · <bdi>{getAgentIdentity(harness).label}</bdi></p>
			{choices.length > 0 && <ApprovalSelector harness={harness} choices={choices} disabled={false}
				selected={effective && (pick ? pick.mode : "inherit")}
				choose={choice => {
					change(choice.value === "inherit" ? undefined : { harness, mode: choice.mode });
					show(false);
				}} />}
			{issue && <p role="status">{issue}</p>}
			{legacy ? <p>Update the host to choose an override.</p> : native ? <p>This agent only uses its own permissions.</p> :
				!!modes.length && <p>Applies to this launch only.</p>}
			{issue && <button className="secondary" onClick={refresh}>Refresh settings</button>}
		</Sheet>}
	</div>;
}
