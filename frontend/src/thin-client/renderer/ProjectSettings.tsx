import { useEffect, useRef, useState } from "react";
import { Bot, MonitorCog } from "../../renderer/components/app-icons";
import { ProjectSettingsDialog } from "../../renderer/components/ProjectSettingsDialog";
import {
	ProjectSettingsForm,
	type ProjectSettingsSaveState,
	type ProjectSettingsSection,
} from "../../renderer/components/ProjectSettingsForm";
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
	const [section, setSection] = useState(initialSection);
	const [saveState, setSaveState] = useState<ProjectSettingsSaveState>({ phase: "idle" });
	const pending = useRef<(() => void) | undefined>(undefined);
	const whenSaved = (action: () => void) => {
		if (saveState.dirty || saveState.requestPending) {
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
	const select = (value: ProjectSettingsSection) => whenSaved(() => setSection(value));
	const busy = saveState.requestPending === true;
	return (
		<ProjectSettingsDialog
			covered={covered}
			layer={{
				title: section === "agents" ? "Agents" : "General",
				remoteHostId: hostId,
				cueBusy: busy,
				isBodyReady: true,
				close: () => whenSaved(close),
				body: () => (
					<>
						<ProjectSettingsForm projectId={projectId} hostId={hostId} section={section} onSaveState={setSaveState} />
						{section === "agents" && (
							<p className="mt-4 px-(--settings-row-inset) text-xs text-settings-muted">
								Effort options appear when the selected harness reports support for that model.
							</p>
						)}
					</>
				),
				navigation: {
					canGoBack: section === "agents",
					canGoForward: section === "general",
					back: () => select("general"),
					forward: () => select("agents"),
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
