import { HostMemoryDirectory } from "../../renderer/components/MemoryOptIn";
import { useMemo, useState } from "react";
import { ProjectSettingsEditor } from "../../renderer/components/ProjectSettingsEditor";
import { LocalAgentPicker, type ProjectSettingsSaveState } from "../../renderer/components/ProjectSettingsForm";
import { DefaultSessionInterface } from "./DefaultSessionInterface";
import { Button } from "../../renderer/components/ui/button";
import { Input } from "../../renderer/components/ui/input";
import { useAgentReadinessQuery } from "../../renderer/hooks/useAgentReadinessQuery";
import { useSettings, type useUpdateSessionInterface } from "../../renderer/hooks/useSettings";
import type { ApprovalMode } from "../../renderer/types/conversation";
import { emptyProjectDefaults } from "./project-defaults";
import { defaultStarterPrompts, useSessionDefaults, saveSessionDefaults, useStarterPrompts, saveStarterPrompts, resetStarterPrompts, type StarterPrompt } from "./session-preferences";

export function SessionDefaults({ hostId, hostLabel, connected, confirmingDiscard, onSaveState, interfaceSetting }: {
	hostId: string; hostLabel: string; connected: boolean; confirmingDiscard: boolean;
	interfaceSetting: ReturnType<typeof useUpdateSessionInterface>;
	onSaveState?: (state: ProjectSettingsSaveState) => void;
}) {
	const saved = useSessionDefaults(hostId);
	const agents = useAgentReadinessQuery(connected, hostId);
	const initial = useMemo(() => ({ ...emptyProjectDefaults, displayName: "New sessions", workerAgent: saved?.harness ?? "", workerModel: saved?.model ?? "", workerMode: saved?.mode ?? "", workerEffort: saved?.effort ?? "", workerPermissions: saved?.approvalMode ?? "auto" }), [hostId]);
	const { settings } = useSettings(hostId, connected);
	const prompts = useStarterPrompts() ?? defaultStarterPrompts;
	const [promptError, setPromptError] = useState("");
	const updatePrompts = (next: StarterPrompt[]) => {
		try { saveStarterPrompts(next); setPromptError(""); }
		catch { setPromptError("Could not save starter prompts in this desktop. Your previous settings are kept."); }
	};
	return <div className="flex flex-col gap-(--size-settings-section-gap)">
		<p className="text-control text-settings-muted [overflow-wrap:anywhere]">For new general sessions on {hostLabel} from this desktop. Project sessions use their project's agent settings.</p>
		<DefaultSessionInterface settings={settings} connected={connected} interfaceSetting={interfaceSetting} />
		<HostMemoryDirectory key={hostId} hostId={hostId} connected={connected} />
		<ProjectSettingsEditor initialValues={initial} section="agents" rolesToEdit={["worker"]}
			capabilities={{ workflow: false, sessionPrefix: false, intake: false, reviewer: false, requiredAgents: false }}
			details={[]} modelHostId={hostId} disabled={!connected || confirmingDiscard} onSaveState={onSaveState}
			renderAgent={(props) => <LocalAgentPicker {...props} hostId={hostId} agentsQuery={agents} />}
			save={async (draft) => {
				if (!draft.workerAgent) throw new Error("Choose a default session harness before saving.");
				saveSessionDefaults(hostId, { harness: draft.workerAgent, model: draft.workerModel, mode: draft.workerMode, effort: draft.workerEffort, approvalMode: (draft.workerPermissions || "auto") as ApprovalMode });
				return { values: draft };
			}} />
		<section className="space-y-2" aria-label="Starter prompts">
			<div>
				<h2 className="text-sm font-semibold">Starter prompts</h2>
				<p className="mt-1 text-control leading-relaxed text-settings-muted">
					Shown in empty chats on all hosts on this desktop. Changes save immediately. Blank prompts stay hidden.
				</p>
			</div>
			<div className="settings-grouped-rows">
				{prompts.map((item, index) => (
					<div key={index} className="settings-content-row space-y-2">
						<div className="flex items-center gap-2">
							<Input aria-label={`Starter prompt ${index + 1} label`} value={item.label} maxLength={120}
								onChange={(event) => updatePrompts(prompts.map((entry, i) => i === index ? { ...entry, label: event.target.value } : entry))} />
							<Button variant="quiet" size="sm" onClick={() => updatePrompts(prompts.filter((_, i) => i !== index))}
								aria-label={`Remove starter prompt ${index + 1}`}>Remove</Button>
						</div>
						<textarea aria-label={`Starter prompt ${index + 1} text`} className="block min-h-20 w-full rounded-md border border-input bg-background p-3 text-sm"
							value={item.prompt} maxLength={8000} onChange={(event) => updatePrompts(prompts.map((entry, i) => i === index ? { ...entry, prompt: event.target.value } : entry))} />
					</div>
				))}
				<div className="settings-content-row flex flex-wrap items-center justify-between gap-2">
					<Button variant="secondary" size="sm" disabled={prompts.length >= 12}
						onClick={() => updatePrompts([...prompts, { label: "New prompt", prompt: "" }])}>Add prompt</Button>
					<Button variant="quiet" size="sm" onClick={() => {
						try { resetStarterPrompts(); setPromptError(""); }
						catch { setPromptError("Could not restore the default starter prompts."); }
					}}>Restore default prompts</Button>
				</div>
			</div>
			{promptError && <p role="alert" className="text-sm text-error">{promptError}</p>}
		</section>
	</div>;
}
