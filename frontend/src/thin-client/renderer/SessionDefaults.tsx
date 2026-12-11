import { HostMemoryDirectory } from "../../renderer/components/MemoryOptIn";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { ProjectSettingsEditor } from "../../renderer/components/ProjectSettingsEditor";
import { LocalAgentPicker, type ProjectSettingsSaveState } from "../../renderer/components/ProjectSettingsForm";
import { SettingsRow } from "../../renderer/components/settings/SettingsRow";
import { SettingsOptionMenu } from "../../renderer/components/settings/SettingsOptionMenu";
import { Button } from "../../renderer/components/ui/button";
import { Input } from "../../renderer/components/ui/input";
import { useAgentReadinessQuery } from "../../renderer/hooks/useAgentReadinessQuery";
import { useSettings, useUpdateSessionInterface } from "../../renderer/hooks/useSettings";
import type { ApprovalMode } from "../../renderer/types/conversation";
import { emptyProjectDefaults } from "./project-defaults";
import { useSessionDefaults, saveSessionDefaults, useStarterPrompts, saveStarterPrompts, resetStarterPrompts, type StarterPrompt } from "./session-preferences";

export function SessionDefaults({ hostId, hostLabel, connected, onSaveState, saveError }: {
	hostId: string; hostLabel: string; connected: boolean;
	onSaveState?: (state: ProjectSettingsSaveState) => void; saveError?: string;
}) {
	const { t } = useTranslation();
	const saved = useSessionDefaults(hostId);
	const agents = useAgentReadinessQuery(connected, hostId);
	const initial = useMemo(() => ({ ...emptyProjectDefaults, displayName: "New sessions", workerAgent: saved?.harness ?? "", workerModel: saved?.model ?? "", workerMode: saved?.mode ?? "", workerEffort: saved?.effort ?? "", workerPermissions: saved?.approvalMode ?? "auto" }), [hostId]);
	const { settings } = useSettings(hostId, connected);
	const interfaceSetting = useUpdateSessionInterface(hostId);
	const customPrompts = useStarterPrompts();
	const prompts = customPrompts ?? (["review", "tests", "trace", "simplify"] as const).map((key) => ({ label: t(`chat.welcome.chip.${key}`), prompt: t(`chat.welcome.prompt.${key}`) }));
	const [promptError, setPromptError] = useState("");
	const updatePrompts = (next: StarterPrompt[]) => {
		try { saveStarterPrompts(next); setPromptError(""); }
		catch { setPromptError("Could not save starter prompts in this desktop. Your previous settings are kept."); }
	};
	return <div className="settings-dialog-body mx-auto flex w-full max-w-5xl flex-col gap-5 p-6">
		<div><h1 className="text-xl font-semibold">Session defaults</h1>
			<p className="mt-2 text-sm text-muted-foreground">For new general sessions on {hostLabel} from this desktop. Project sessions use their project's agent settings.</p></div>
		<SettingsRow label="Default session interface" description="The host uses this interface for new sessions. Existing sessions keep their interface.">
			<SettingsOptionMenu aria-label="Default session interface" value={settings?.defaultSessionMode ?? "chat"}
				options={[{ value: "chat", label: "Chat UI" }, { value: "tui", label: "Terminal UI" }]}
				disabled={!connected || interfaceSetting.saving || !settings}
				onChange={(value) => interfaceSetting.update(value as "chat" | "tui")} />
		</SettingsRow>
		{interfaceSetting.error && <p role="alert" className="text-sm text-error">{interfaceSetting.error}</p>}
		<HostMemoryDirectory key={hostId} hostId={hostId} connected={connected} />
		<ProjectSettingsEditor initialValues={initial} section="agents" rolesToEdit={["worker"]}
			capabilities={{ workflow: false, sessionPrefix: false, intake: false, reviewer: false, requiredAgents: false }}
			details={[]} modelHostId={hostId} disabled={!connected} onSaveState={onSaveState}
			renderAgent={(props) => <LocalAgentPicker {...props} hostId={hostId} agentsQuery={agents} />}
			save={async (draft) => {
				if (!draft.workerAgent) throw new Error("Choose a default session harness before saving.");
				saveSessionDefaults(hostId, { harness: draft.workerAgent, model: draft.workerModel, mode: draft.workerMode, effort: draft.workerEffort, approvalMode: (draft.workerPermissions || "auto") as ApprovalMode });
				return { values: draft };
			}} />
		{saveError && <p role="alert" className="text-sm text-error">{saveError}</p>}
		<section className="flex flex-col gap-3 border-t border-border pt-5" aria-label="Starter prompts">
			<h2 className="font-medium">Starter prompts</h2>
			<p className="text-sm text-muted-foreground">Shown below “What do you want to work on?” in empty chats on all hosts in this desktop. Changes save immediately. Blank prompts stay hidden; remove all rows to hide suggestions.</p>
			{prompts.map((item, index) => <div key={index} className="flex flex-col gap-2 rounded-lg border border-border p-3">
				<Input aria-label={`Starter prompt ${index + 1} label`} value={item.label} maxLength={120} onChange={(event) => updatePrompts(prompts.map((entry, i) => i === index ? { ...entry, label: event.target.value } : entry))} />
				<textarea aria-label={`Starter prompt ${index + 1} text`} className="min-h-20 w-full rounded-md border border-input bg-background p-2 text-sm" value={item.prompt} maxLength={8000} onChange={(event) => updatePrompts(prompts.map((entry, i) => i === index ? { ...entry, prompt: event.target.value } : entry))} />
				<Button variant="quiet" size="sm" onClick={() => updatePrompts(prompts.filter((_, i) => i !== index))} aria-label={`Remove starter prompt ${index + 1}`}>Remove</Button>
			</div>)}
			<div className="flex gap-2"><Button variant="secondary" size="sm" disabled={prompts.length >= 12} onClick={() => updatePrompts([...prompts, { label: "New prompt", prompt: "" }])}>Add prompt</Button>
				<Button variant="quiet" size="sm" onClick={() => { try { resetStarterPrompts(); setPromptError(""); } catch { setPromptError("Could not restore the default starter prompts."); } }}>Restore default prompts</Button></div>
			{promptError && <p role="alert" className="text-sm text-error">{promptError}</p>}
		</section>
	</div>;
}
