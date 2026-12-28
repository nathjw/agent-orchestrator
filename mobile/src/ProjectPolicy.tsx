import { useState } from "react";
import { approvalCopyFor, type ApprovalMode } from "../../packages/product-ui/src/approval";
import type { Host } from "./hosts";
import { SettingSwitch } from "./SettingSwitch";
import { Sheet } from "./Surface";

export type SavedPolicy = {
	projectId: string; name: string; revision: string;
	shared?: ApprovalMode; worker?: ApprovalMode; orchestrator?: ApprovalMode;
};

export function portable(harness: string, mode: ApprovalMode) {
	return harness === "codex" && mode === "default" ? "bypass-permissions" : mode;
}

export function ProjectPolicy({ project, host, orchestrator, harness, mode, staged, disabled, pending, change }: {
	project: SavedPolicy; host: Host; orchestrator: boolean; harness: string; mode: ApprovalMode;
	staged: boolean; disabled: boolean; pending: boolean; change: (save: boolean) => Promise<"review" | void>;
}) {
	const [action, review] = useState<{ save: boolean; revision: string }>();
	const copy = approvalCopyFor(harness);
	const saved = (orchestrator ? project.orchestrator : project.worker) ?? project.shared;
	const result = portable(harness, mode);
	const checked = saved === mode || saved === result;
	const any = project.shared || project.worker || project.orchestrator;
	const help = staged ? "Apply this choice before remembering it" :
		!checked && saved ? "Saved · " + copy[saved].label :
		!checked && any ? "Another role has a saved policy." : "";
	const saving = action?.save === true;
	const changed = action && action.revision !== project.revision;
	const start = (save: boolean) => review({ save, revision: project.revision });
	const label = (value?: ApprovalMode) => value ? copy[value].label : "None";
	const override = (value?: ApprovalMode) => value ? label(value) : "No override";
	const close = () => review(undefined);
	return <>
		<SettingSwitch label="Remember for this project" enabled={checked} help={help} disabled={disabled || staged}
			change={start} />
		{!checked && any && <button className="ghost" disabled={disabled || staged}
			onClick={() => start(false)}>Forget saved policy</button>}
		{action && <Sheet title={saving ? "Remember for this project?" : "Forget saved policy?"} small close={close} dismissDisabled={pending}
			actions={<div className="model-actions">
				<button className="secondary" onClick={close} disabled={pending}>Cancel</button>
				<button disabled={disabled || staged || (!saving && !any)} onClick={async () => {
					if (changed) start(saving);
					else if (await change(saving) !== "review") close();
				}}>{pending ? "Checking…" : changed ? "Review changes" : saving ? "Save" : "Forget"}</button>
			</div>}>
			{changed && <p role="alert">Project settings changed. Check the updated defaults before confirming.</p>}
			<p className="policy-recipient"><strong><bdi>{project.name}</bdi></strong> · <bdi>{host.label}</bdi><br /><small>{host.address}</small></p>
			<p>This chat · {label(mode)}<br />Project default · {label(project.shared)}<br />
				Worker · {override(project.worker)}<br />Orchestrator · {override(project.orchestrator)}</p>
			<p>Future workers and orchestrators {saving ? <>will use <strong>{label(result)}</strong>.</> :
				<>will use their usual defaults. Forget clears the saved project policy and won’t restore previous overrides.</>}</p>
			{saving && result === "bypass-permissions" && <p className="policy-warning"><strong>Full access.</strong> Agents can edit files and run commands without asking.</p>}
			{saving && result === "default" && <p className="policy-warning">Codex treats this default as Full access. It can edit files and run commands without asking.</p>}
			<p>Both role overrides will be cleared. Existing chats keep their own policy.</p>
		</Sheet>}
	</>;
}
