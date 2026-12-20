import { useEffect, useState } from "react";
import { Bot, Columns2, Folder, MessageSquare } from "../../renderer/components/app-icons";
import { ProjectSettingsDialog } from "../../renderer/components/ProjectSettingsDialog";
import type { ProjectSettingsSaveState } from "../../renderer/components/ProjectSettingsForm";
import type { SettingsModal } from "../../renderer/stores/ui-store";
import { Button } from "../../renderer/components/ui/button";
import { useUpdateSessionInterface } from "../../renderer/hooks/useSettings";
import { RemoteHarnesses } from "./Harnesses";
import { ProjectDefaults } from "./ProjectDefaults";
import { SessionDefaults } from "./SessionDefaults";
import { WorkItemDefaults } from "./WorkItemDefaults";

const sections = [
	{ id: "project", label: "Project defaults", icon: Folder },
	{ id: "workItems", label: "Work item defaults", icon: Columns2 },
	{ id: "session", label: "Session defaults", icon: MessageSquare },
	{ id: "harnesses", label: "Harnesses", icon: Bot },
] as const;

type HostSettingsSection = (typeof sections)[number]["id"];

export function HostSettings({
	hostId, hostLabel, connected, confirmingDiscard, afterSaved, close, saveState, onSaveState, harnessRequest,
}: {
	hostId: string;
	hostLabel: string;
	connected: boolean;
	confirmingDiscard: boolean;
	afterSaved: (action: () => void) => void;
	close: () => void;
	saveState: ProjectSettingsSaveState;
	onSaveState: (state: ProjectSettingsSaveState) => void;
	harnessRequest?: Extract<SettingsModal, { scope: "global" }>;
}) {
	// A recovery shortcut can open the dialog or arrive from a defaults picker.
	// Keep its login/diagnostics intent only for that visit to Harnesses.
	const [{ section, request }, setPage] = useState<{
		section: HostSettingsSection;
		request?: typeof harnessRequest;
	}>(() => ({ section: harnessRequest ? "harnesses" : "project", request: harnessRequest }));
	const select = (next: HostSettingsSection, intent?: typeof harnessRequest) => {
		if (section === next && !intent) return;
		afterSaved(() => {
			onSaveState({ phase: "idle" });
			setPage({ section: next, request: intent });
		});
	};
	useEffect(() => {
		if (harnessRequest && harnessRequest !== request) select("harnesses", harnessRequest);
	}, [harnessRequest]);
	const index = sections.findIndex(({ id }) => id === section);
	const busy = connected && saveState.requestPending === true;
	const interfaceSetting = useUpdateSessionInterface(hostId);
	const defaults = { hostId, hostLabel, connected, onSaveState, interfaceSetting, confirmingDiscard };
	const body = () => {
		switch (section) {
			case "project": return <ProjectDefaults {...defaults} />;
			case "workItems": return <WorkItemDefaults hostId={hostId} hostLabel={hostLabel} onSaveState={onSaveState} />;
			case "session": return <SessionDefaults {...defaults} />;
			case "harnesses": return connected ? (
				<RemoteHarnesses
					hostId={hostId}
					focusAgentId={request?.focusAgentId}
					startLogin={request?.startLogin}
					showDiagnostics={request?.showDiagnostics}
				/>
			) : <p>Connect to this host to manage harnesses.</p>;
		}
	};
	return (
		<ProjectSettingsDialog
			navLabel="Host settings"
			description="Manage project, work item and session defaults and harnesses for this host."
			layer={{
				title: sections[index].label,
				remoteHostId: hostId,
				remoteHostLabel: hostLabel,
				bodyKey: section,
				cueBusy: busy,
				isBodyReady: true,
				close,
				body,
				navigation: {
					canGoBack: !busy && index > 0,
					canGoForward: !busy && index < sections.length - 1,
					back: () => select(sections[index - 1].id),
					forward: () => select(sections[index + 1].id),
				},
				navItems: sections.map((item) => ({
					...item,
					active: section === item.id,
					disabled: busy,
					onSelect: () => select(item.id),
				})),
			}}
			footer={saveState.error && section !== "workItems" ? (
				<div className="space-y-2 p-3 text-xs text-destructive" role="alert">
					<p>{saveState.error}</p>
					{connected && saveState.dirty && (
						<Button variant="link" size="sm" type="submit" form="project-settings-form">Retry</Button>
					)}
				</div>
			) : busy && (
				<p className="p-3 text-xs text-muted-foreground" role="status">Saving…</p>
			)}
		/>
	);
}
