import { useEffect, useState } from "react";
import type { ClientCheck } from "../../shared/client-update";
import { Button } from "../../renderer/components/ui/button";
import { aoBridge } from "../../renderer/lib/bridge";

function formatTime(timestamp: number) {
	return new Date(timestamp).toLocaleString(undefined, { dateStyle: "short", timeStyle: "short" });
}

export function CheckTimes({ checkedAt, nextCheckAt, retry }: {
	checkedAt?: number; nextCheckAt?: number; retry: boolean;
}) {
	return (
		<div className="flex flex-wrap gap-x-5 gap-y-1 text-xs text-muted-foreground">
			<span>Last successful check · {checkedAt ? formatTime(checkedAt) : "Never"}</span>
			{nextCheckAt !== undefined && nextCheckAt > 0 && <span>{retry ? "Next retry" : "Next check"} · {formatTime(nextCheckAt)}</span>}
		</div>
	);
}

const failures = {
	login: "GitHub access failed. On this desktop, run gh auth login --hostname github.com with the OS keyring unlocked and verify repository access.",
	github: "GitHub denied access. Check repository visibility and API rate limits, then retry.",
	offline: "Desktop offline. Reconnect to the network and try again.",
	check: "Release check failed. Check this desktop’s connection to GitHub and verify the release files are available.",
};

function describe(status: ClientCheck) {
	if (status.mode === "unmanaged") return "Unmanaged installation. Use the desktop installer to enable updates.";
	if (status.mode === "invalid") return "Couldn’t verify this installation. Reinstall with the desktop installer to enable updates.";
	if (status.checking) return "Checking for updates…";
	if (status.error) return failures[status.error];
	if (status.offeredTag) return "Check again to review the update and confirm a restart.";
	return status.checkedAt ? "Up to date. No newer compatible stable release." : "Waiting for the first release check.";
}

export function ClientUpdateControls() {
	const bridge = aoBridge.app.clientUpdate;
	const [status, setStatus] = useState<ClientCheck>();
	const [failed, setFailed] = useState(false);
	useEffect(() => {
		if (!bridge?.status) return;
		let current = true;
		const stop = bridge.onStatus(next => {
			current = false;
			setFailed(false);
			setStatus(next);
		});
		void bridge.status().then(initial => {
			if (current) setStatus(initial);
		}).catch(() => { if (current) setFailed(true); });
		return () => { current = false; stop(); };
	}, [bridge]);

	if (!bridge?.status || !status) return <p role="status" className="text-sm">
		{!bridge?.status || failed ? "Update status unavailable. Restart the desktop or use the desktop installer." : "Reading update status…"}
	</p>;
	return (
		<div className="max-w-2xl space-y-3 text-sm">
			<div className="flex flex-wrap items-center gap-3">
				<span className="mr-auto">Desktop {status.installedTag}
					{status.offeredTag && ` · ${status.error ? "Last offered" : "Available"} ${status.offeredTag}`}
				</span>
				<Button variant="secondary" size="sm" disabled={status.mode !== "managed" || status.checking}
					onClick={() => void bridge.checkNow().catch(() => setFailed(true))}>Check for updates now</Button>
			</div>
			<p role="status" className={failed || status.error ? "text-warning" : "text-muted-foreground"}>
				{failed ? "Couldn’t start a check. Restart the desktop and try again." : describe(status)}
			</p>
			{status.mode === "managed" && <CheckTimes checkedAt={status.checkedAt} nextCheckAt={status.nextCheckAt} retry={Boolean(status.error)} />}
		</div>
	);
}
