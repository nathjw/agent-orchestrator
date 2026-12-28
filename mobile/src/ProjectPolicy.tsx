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

// A project can launch different agents for each role. Only the live chat
// and its own saved selection use the current agent's vocabulary.
const projectCopy = approvalCopyFor();
function savedLabel(value: ApprovalMode | undefined, empty: string) {
	if (!value) return empty;
	return projectCopy[value].label + (value === "default" ? " (Full access in Codex)" : "");
}

const effects: Record<ApprovalMode, string> = {
	"accept-edits": "Codex asks before edits and commands that need approval. OpenCode and DSH automatically approve edit, delete and move requests that offer Allow once.",
	auto: "Codex asks about potentially unsafe actions. OpenCode and DSH automatically approve every request that offers Allow once, including commands.",
	default: "Codex treats this as Full access. It can edit files and run commands without asking. OpenCode leaves requests to you.",
	"bypass-permissions": "Full access. Agents can edit files and run commands without asking.",
};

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
	const next = saving ? result : "auto";
	const changed = action && action.revision !== project.revision;
	const start = (save: boolean) => review({ save, revision: project.revision });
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
			<p>This chat · {copy[mode].label}<br />Project default · {savedLabel(project.shared, "None")}<br />
				Worker · {savedLabel(project.worker, "No override")}<br />Orchestrator · {savedLabel(project.orchestrator, "No override")}</p>
			<p>Future workers and orchestrators default to <strong>{projectCopy[next].label}</strong>. Agents with only native permissions keep their own settings.</p>
			<p className="policy-warning">{effects[next]}</p>
			{!saving && <p>Forget clears the project default and won’t restore previous overrides.</p>}
			<p>Both role overrides will be cleared. Existing chats keep their own policy.</p>
		</Sheet>}
	</>;
}
