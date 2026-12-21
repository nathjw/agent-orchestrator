import { useState, type ComponentProps } from "react";
import { LocalHarnessContent } from "../../renderer/components/settings/harness/LocalHarnessContent";

const preferenceKey = "ao.thin.harnesses.show-all";

/** Keep the upstream harness manager; only its catalogue presentation changes. */
export function RemoteHarnesses({
	hostId,
	...props
}: { hostId: string } & Pick<
	ComponentProps<typeof LocalHarnessContent>,
	"focusAgentId" | "startLogin" | "showDiagnostics"
>) {
	const [showAll, setShowAll] = useState(() => {
		try {
			return localStorage.getItem(preferenceKey) === "true";
		} catch {
			return false;
		}
	});
	return (
		<div className="flex min-h-0 flex-1 flex-col gap-(--size-settings-section-gap)">
			<label className="settings-content-row flex shrink-0 items-center justify-between gap-3 rounded-md bg-card text-sm text-settings-label">
				Show all harnesses
				<input
					className="size-4 accent-primary"
					type="checkbox"
					checked={showAll}
					onChange={(event) => {
						const checked = event.target.checked;
						setShowAll(checked);
						try {
							localStorage.setItem(preferenceKey, String(checked));
						} catch {
							// The view still works when browser preference storage is unavailable.
						}
					}}
				/>
			</label>
			<LocalHarnessContent
				{...props}
				hostId={hostId}
				search=""
				filterAgent={(_agentId, readiness) =>
					(showAll || readiness?.installation.state === "installed")}
			/>
		</div>
	);
}
