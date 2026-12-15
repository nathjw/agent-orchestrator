import type { UpdateNavigation } from "./IdleDetails";
import { Monitor, Paintbrush, Server } from "../../renderer/components/app-icons";
import { ProjectSettingsDialog } from "../../renderer/components/ProjectSettingsDialog";
import { Button } from "../../renderer/components/ui/button";
import type { DaemonHost } from "./daemon-updates";
import { useUiStore } from "../../renderer/stores/ui-store";
import { ChatWidthPicker } from "./chat-width";
import { ClientUpdateControls } from "./UpdateChecks";
import { HostsForm } from "./HostsForm";

/** Desktop-wide preferences; host-specific settings stay in their host menus. */
export function ThinSettings({ hosts, navigation, onSaved }: { hosts: DaemonHost[]; navigation?: UpdateNavigation; onSaved: () => void }) {
	const settings = useUiStore((state) => state.settingsModal);
	const theme = useUiStore((state) => state.themePreference);
	const setTheme = useUiStore((state) => state.setThemePreference);
	const close = useUiStore((state) => state.closeSettings);
	if (settings?.scope !== "global" || settings.section === "harness") return null;
	const remoteHosts = settings.section === "remoteHosts";
	const clientUpdates = settings.section === "clientUpdates";
	const select = (section: "general" | "remoteHosts" | "clientUpdates") =>
		useUiStore.getState().openGlobalSettings(section, { preserveProject: true });
	return (
		<ProjectSettingsDialog
			navLabel="Settings"
			description="Manage appearance, remote hosts and client updates for this desktop."
			layer={{
				title: remoteHosts ? "Remote hosts" : clientUpdates ? "Client updates" : "Appearance",
				cueBusy: false,
				isBodyReady: true,
				close,
				navigation: {
					canGoBack: remoteHosts || clientUpdates,
					canGoForward: !clientUpdates,
					back: () => select(clientUpdates ? "remoteHosts" : "general"),
					forward: () => select(remoteHosts ? "clientUpdates" : "remoteHosts"),
				},
				navItems: [
					{ id: "appearance", label: "Appearance", icon: Paintbrush, active: !remoteHosts && !clientUpdates, onSelect: () => select("general") },
					{ id: "hosts", label: "Remote hosts", icon: Server, active: remoteHosts, onSelect: () => select("remoteHosts") },
					{ id: "clientUpdates", label: "Client updates", icon: Monitor, active: clientUpdates, onSelect: () => select("clientUpdates") },
				],
				body: () => clientUpdates ? <ClientUpdateControls /> : remoteHosts ? <HostsForm hosts={hosts} navigation={navigation} onSaved={onSaved} embedded /> : (
					<div className="space-y-5">
						<div className="flex items-center justify-between gap-3"><span className="text-sm">Chat width</span><ChatWidthPicker /></div>
						<div className="flex items-center justify-between gap-3">
							<span className="text-sm">Theme</span>
							<div className="flex gap-2">
								{(["system", "light", "dark"] as const).map((value) => (
									<Button key={value} variant={theme === value ? "primary" : "quiet"} onClick={() => setTheme(value)}>{value}</Button>
								))}
							</div>
						</div>
					</div>
				),
			}}
		/>
	);
}
