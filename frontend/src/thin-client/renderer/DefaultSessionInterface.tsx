import { SettingsOptionMenu } from "../../renderer/components/settings/SettingsOptionMenu";
import { SettingsRow } from "../../renderer/components/settings/SettingsRow";
import type { Settings, useUpdateSessionInterface } from "../../renderer/hooks/useSettings";

export function DefaultSessionInterface({ settings, connected, interfaceSetting }: {
	settings?: Settings;
	connected: boolean;
	interfaceSetting: ReturnType<typeof useUpdateSessionInterface>;
}) {
	return (
		<div className="settings-grouped-rows">
			<SettingsRow label="Default session interface" description="For new tasks and sessions on this host. Existing sessions keep their interface.">
				<SettingsOptionMenu
					aria-label="Default session interface"
					value={settings?.defaultSessionMode ?? "chat"}
					options={[
						{ value: "chat", label: "Chat UI" },
						{ value: "tui", label: "Terminal UI" },
					]}
					disabled={!connected || interfaceSetting.saving || !settings}
					onChange={interfaceSetting.update}
				/>
			</SettingsRow>
			{interfaceSetting.error && (
				<p role="alert" className="settings-content-row text-sm text-destructive">{interfaceSetting.error}</p>
			)}
		</div>
	);
}
