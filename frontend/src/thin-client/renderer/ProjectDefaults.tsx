import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ProjectSettingsEditor } from "../../renderer/components/ProjectSettingsEditor";
import { LocalAgentPicker, type ProjectSettingsSaveState } from "../../renderer/components/ProjectSettingsForm";
import { SettingsOptionMenu } from "../../renderer/components/settings/SettingsOptionMenu";
import { SettingsRow } from "../../renderer/components/settings/SettingsRow";
import { useAgentReadinessQuery, loadProjectAgentDefaults } from "../../renderer/hooks/useAgentReadinessQuery";
import { useSettings, useUpdateSessionInterface } from "../../renderer/hooks/useSettings";
import { emptyProjectDefaults, readProjectDefaults, saveProjectDefaults } from "./project-defaults";
import { clientForHost } from "../../renderer/lib/host-clients";
import { apiErrorException } from "../../renderer/lib/api-error-exception";

export function ProjectDefaults({
	hostId,
	hostLabel,
	connected,
	onSaveState,
	saveError,
}: {
	hostId: string;
	hostLabel: string;
	connected: boolean;
	onSaveState?: (state: ProjectSettingsSaveState) => void;
	saveError?: string;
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
	const updateInterface = useUpdateSessionInterface(hostId);
	return (
		<div className="settings-dialog-body mx-auto flex w-full max-w-5xl flex-col gap-5 p-6">
			<div>
				<h1 className="text-xl font-semibold">Project defaults</h1>
				<p className="mt-2 text-sm text-muted-foreground">
					Role defaults are used for new projects on {hostLabel} created from this desktop. Existing projects keep their worker, orchestrator and reviewer settings.
				</p>
				<p className="mt-2 text-xs text-muted-foreground">Effort options depend on the selected harness and model.</p>
				<p className="mt-2 text-sm text-muted-foreground">General agents are saved on {hostLabel}, available to every client and the ao CLI. Projects inherit them until customized.</p>
			</div>
			<SettingsRow
				label="Default session interface"
				description="Applies to new sessions on this host. Running agents keep their current interface."
			>
				<SettingsOptionMenu
					aria-label="Default session interface"
					value={settings?.defaultSessionMode ?? "chat"}
					options={[
						{ value: "chat", label: "Chat UI" },
						{ value: "tui", label: "Terminal UI" },
					]}
					disabled={!connected || updateInterface.saving || !settings}
					onChange={(value) => updateInterface.update(value as "chat" | "tui")}
				/>
			</SettingsRow>
			{updateInterface.error && (
				<p role="alert" className="text-sm text-destructive">
					{updateInterface.error}
				</p>
			)}
			{defaults.data && settings ? (
				<ProjectSettingsEditor
					initialValues={{ ...defaults.data, generalAgents: settings.generalAgents }}
					generalAgentPresets={settings.generalAgents !== undefined ? { scope: "global" } : undefined}
					onSaveState={onSaveState}
					section="agents"
					disabled={!connected}
					capabilities={{
						workflow: false,
						sessionPrefix: false,
						intake: false,
						reviewer: true,
						requiredAgents: true,
						workersRequestReview: true,
					}}
					details={[]}
					modelScope={() => ""}
					modelHostId={hostId}
					renderAgent={(props) => <LocalAgentPicker {...props} projectId="" hostId={hostId} agentsQuery={agents} />}
					save={async (values) => {
						if (values.generalAgents !== undefined && JSON.stringify(values.generalAgents) !== JSON.stringify(settings.generalAgents)) {
							const { error } = await clientForHost(hostId).PUT("/api/v1/settings/general-agents", { body: { generalAgents: values.generalAgents } });
							if (error) throw apiErrorException(error);
							await queryClient.invalidateQueries({ queryKey: ["settings", hostId] });
						}
						const { generalAgents: _generalAgents, ...roleDefaults } = values;
						saveProjectDefaults(hostId, roleDefaults);
						queryClient.setQueryData(key, roleDefaults);
						return { values };
					}}
				/>
			) : (
				<p className="text-sm text-muted-foreground">Loading project defaults…</p>
			)}
			{saveError && (
				<p role="alert" className="text-sm text-destructive">
					{saveError}
				</p>
			)}
		</div>
	);
}
