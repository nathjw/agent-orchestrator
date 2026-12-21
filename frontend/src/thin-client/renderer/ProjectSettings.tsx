import { useEffect, useRef, useState } from "react";
import { Bot, Columns2, MonitorCog } from "../../renderer/components/app-icons";
import { ProjectSettingsDialog } from "../../renderer/components/ProjectSettingsDialog";
import {
	ProjectSettingsForm,
	type ProjectSettingsSaveState,
	type ProjectSettingsSection,
} from "../../renderer/components/ProjectSettingsForm";
import { WorkItemDefaults } from "./WorkItemDefaults";
import { Button } from "../../renderer/components/ui/button";
import { useUiStore } from "../../renderer/stores/ui-store";

/** The upstream modal and editor, scoped to an explicitly selected remote host. */
export function RemoteProjectSettings({
	projectId,
	hostId,
	section: initialSection = "general",
	covered = false,
}: {
	projectId: string;
	hostId: string;
	section?: ProjectSettingsSection;
	covered?: boolean;
}) {
	const close = useUiStore((state) => state.closeSettings);
	const [section, setSection] = useState<ProjectSettingsSection | "workItems">(initialSection);
	const [saveState, setSaveState] = useState<ProjectSettingsSaveState>({ phase: "idle" });
	const pending = useRef<(() => void) | undefined>(undefined);
	useEffect(() => {
		if (!saveState.dirty && !saveState.requestPending) return;
		const guard = (event: BeforeUnloadEvent) => event.preventDefault();
		window.addEventListener("beforeunload", guard);
		return () => window.removeEventListener("beforeunload", guard);
	}, [saveState.dirty, saveState.requestPending]);
	const whenSaved = (action: () => void) => {
		if ((saveState.dirty || saveState.requestPending) && !saveState.unsaveable) {
			pending.current = action;
			(document.getElementById("project-settings-form") as HTMLFormElement | null)?.requestSubmit();
		} else action();
	};
	useEffect(() => {
		if (saveState.phase !== "saved" || saveState.dirty || !pending.current) return;
		const action = pending.current;
		pending.current = undefined;
		action();
	}, [saveState]);
	const select = (value: ProjectSettingsSection | "workItems") => whenSaved(() => setSection(value));
	const busy = saveState.requestPending === true;
	return (
		<ProjectSettingsDialog
			projectLayout
			covered={covered}
			layer={{
				title: section === "workItems" ? "Work items" : section === "agents" ? "Agents" : "General",
				remoteHostId: hostId,
				bodyKey: section,
				cueBusy: busy,
				isBodyReady: true,
				close: () => whenSaved(close),
				body: () => (
					section === "workItems" ? <WorkItemDefaults hostId={hostId} projectId={projectId} onSaveState={setSaveState} /> : <ProjectSettingsForm projectId={projectId} hostId={hostId} section={section} onSaveState={setSaveState} />
				),
				navigation: {
					canGoBack: section !== "general",
					canGoForward: section !== "workItems",
					back: () => select(section === "workItems" ? "agents" : "general"),
					forward: () => select(section === "general" ? "agents" : "workItems"),
				},
				navItems: [
					{
						id: "general",
						label: "General",
						icon: MonitorCog,
						active: section === "general",
						disabled: busy,
						onSelect: () => select("general"),
					},
					{
						id: "agents",
						label: "Agents",
						icon: Bot,
						active: section === "agents",
						disabled: busy,
						onSelect: () => select("agents"),
					},
					{ id: "workItems", label: "Work items", icon: Columns2, active: section === "workItems", disabled: busy, onSelect: () => select("workItems") },
				],
			}}
			footer={
				saveState.phase === "failed" || saveState.replacementError ? (
					<div className="space-y-2 p-3 text-xs text-destructive" role="alert">
						<p>{saveState.error ?? saveState.replacementError}</p>
						<Button variant="link" size="sm" onClick={() => saveState.retry?.()}>
							Retry
						</Button>
					</div>
				) : saveState.phase === "saving" || saveState.phase === "pending" ? (
					<p className="p-3 text-xs text-muted-foreground" role="status">
						Saving…
					</p>
				) : undefined
			}
		/>
	);
}
