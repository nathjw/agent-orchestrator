import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ProjectSettingsEditor } from "../../renderer/components/ProjectSettingsEditor";
import { LocalAgentPicker, type ProjectSettingsSaveState } from "../../renderer/components/ProjectSettingsForm";
import { SettingsOptionMenu } from "../../renderer/components/settings/SettingsOptionMenu";
import { SettingsRow } from "../../renderer/components/settings/SettingsRow";
import { useAgentReadinessQuery, loadProjectAgentDefaults } from "../../renderer/hooks/useAgentReadinessQuery";
import { useSettings, type useUpdateSessionInterface } from "../../renderer/hooks/useSettings";
import { emptyProjectDefaults, readProjectDefaults, saveProjectDefaults } from "./project-defaults";
import { clientForHost } from "../../renderer/lib/host-clients";
import { apiErrorException } from "../../renderer/lib/api-error-exception";
import { defaultReviewerHarness } from "../../renderer/lib/reviewer-harnesses";

export function ProjectDefaults({
	hostId,
	hostLabel,
	connected,
	confirmingDiscard,
	interfaceSetting,
	onSaveState,
}: {
	hostId: string;
	hostLabel: string;
	connected: boolean;
	confirmingDiscard?: boolean;
	interfaceSetting: ReturnType<typeof useUpdateSessionInterface>;
	onSaveState?: (state: ProjectSettingsSaveState) => void;
}) {
	const queryClient = useQueryClient();
	const agents = useAgentReadinessQuery(connected, hostId);
	const key = ["thin-project-defaults", hostId];
	const defaults = useQuery({
		queryKey: key,
		queryFn: async () => {
			const saved = readProjectDefaults(hostId);
			if (saved) return saved;
			const ranked = connected ? await loadProjectAgentDefaults(queryClient, hostId) : undefined;
			return {
				...emptyProjectDefaults,
				workerAgent: ranked?.workerAgent ?? "",
				orchestratorAgent: ranked?.orchestratorAgent ?? "",
				reviewerHarness: ranked?.reviewerAgent ?? "",
			};
		},
	});
	const { settings } = useSettings(hostId, connected);
	return (
		<div className="flex flex-col gap-5">
			<p className="text-sm text-muted-foreground">
				Defaults for new projects created from this desktop on {hostLabel}.
			</p>
			<SettingsRow
				label="Default session interface"
				description="For new tasks and sessions."
			>
				<SettingsOptionMenu
					aria-label="Default session interface"
					value={settings?.defaultSessionMode ?? "chat"}
					options={[
						{ value: "chat", label: "Chat UI" },
						{ value: "tui", label: "Terminal UI" },
					]}
					disabled={!connected || interfaceSetting.saving || !settings}
					onChange={(value) => interfaceSetting.update(value as "chat" | "tui")}
				/>
			</SettingsRow>
			{interfaceSetting.error && (
				<p role="alert" className="text-sm text-destructive">
					{interfaceSetting.error}
				</p>
			)}
			{defaults.data && settings ? (
				<ProjectSettingsEditor
					initialValues={{ ...defaults.data, generalAgents: settings.generalAgents, promptGuidance: settings.promptGuidance }}
					promptGuidance={settings.promptGuidanceDefaults ? { scope: "host", inherited: settings.promptGuidanceDefaults } : undefined}
					generalAgentPresets={settings.generalAgents !== undefined ? { scope: "global" } : undefined}
					onSaveState={onSaveState}
					section="agents"
					disabled={!connected || confirmingDiscard}
					capabilities={{
						workflow: false,
						sessionPrefix: false,
						intake: false,
						reviewer: true,
 additionalReviewers: true,
						requiredAgents: true,
						workersRequestReview: true,
					}}
					details={[]}
					modelHostId={hostId}
					defaultReviewer={(draft) => defaultReviewerHarness(draft.workerAgent)}
					renderAgent={(props) => <LocalAgentPicker {...props} hostId={hostId} agentsQuery={agents} />}
					save={async (values) => {
						if (values.promptGuidance !== undefined && JSON.stringify(values.promptGuidance) !== JSON.stringify(settings.promptGuidance)) {
							const { error } = await clientForHost(hostId).PUT("/api/v1/settings/prompt-guidance", { body: { promptGuidance: values.promptGuidance } });
							if (error) throw apiErrorException(error);
							await queryClient.invalidateQueries({ queryKey: ["settings", hostId] });
						}
						if (values.generalAgents !== undefined && JSON.stringify(values.generalAgents) !== JSON.stringify(settings.generalAgents)) {
							const { error } = await clientForHost(hostId).PUT("/api/v1/settings/general-agents", { body: { generalAgents: values.generalAgents } });
							if (error) throw apiErrorException(error);
							await queryClient.invalidateQueries({ queryKey: ["settings", hostId] });
						}
						const { generalAgents: _generalAgents, promptGuidance: _promptGuidance, ...roleDefaults } = values;
						saveProjectDefaults(hostId, roleDefaults);
						queryClient.setQueryData(key, roleDefaults);
						return { values };
					}}
				/>
			) : (
				<p className="text-sm text-muted-foreground">Loading project defaults…</p>
			)}
		</div>
	);
}
