import { useState, type ComponentProps } from "react";
import { LocalHarnessContent } from "../../renderer/components/settings/harness/LocalHarnessContent";

const preferenceKey = "ao.thin.harnesses.show-all";
const quietAgents = { "unreal-agent": "Built into host" };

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
		<div className="flex min-h-0 flex-1 flex-col gap-4">
			<label className="flex w-fit items-center gap-2 text-sm text-settings-muted">
				<input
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
				Show all harnesses
			</label>
			<LocalHarnessContent
				{...props}
				hostId={hostId}
				search=""
				filterAgent={(agentId, readiness) =>
					showAll || (agentId !== "unreal-agent" && readiness?.installation.state === "installed")
				}
				quietAgents={quietAgents}
			/>
		</div>
	);
}
