import { RotateCw, WifiOff } from "@/components/app-icons";
import { Button } from "./ui/button";
import { Tooltip, TooltipContent, TooltipTrigger } from "./ui/tooltip";
import { noDragStyle } from "./PageTopbar";
import { formatTimeCompact } from "../lib/format-time";
import { useShellMaybe } from "../lib/shell-context";
import { useUiStore } from "../stores/ui-store";
import type { RemoteHost } from "../lib/remote-hosts";

export function hostOfflineReason(host: RemoteHost | undefined) {
	return host?.failureReason === "unauthorized" ? "The host rejected this device. Pair again with a new pairing code from the host." as const
		: host?.failureReason === "incompatible" ? "Orchestrator versions are incompatible. Update Orchestrator on this computer and the remote host." as const
		: "Host is offline. Check its address and password." as const;
}

export function HostOfflineStatus({ host, label, updatedAt }: { host: RemoteHost | undefined; label: string; updatedAt?: number }) {
	const shell = useShellMaybe();
	if (host?.failureReason === "restart") return null;
	const action = host?.status === "connecting"
		? <Button type="button" size="sm" variant="secondary" disabled>Connecting</Button>
		: host?.failureReason === "unauthorized"
			? <Button type="button" size="sm" variant="secondary" onClick={() => useUiStore.getState().openGlobalSettings("remoteHosts", { preserveProject: true })}>{`Edit ${label}`}</Button>
			: <Button type="button" size="sm" variant="secondary" aria-label={`Retry ${label}`} disabled={!shell?.retryRemoteHosts} onClick={() => shell?.retryRemoteHosts?.()}>
				<RotateCw className="size-3.5" aria-hidden="true" />
				Retry
			</Button>;
	return (
		<div className="flex min-w-0 items-center gap-2 text-xs" data-testid="host-offline" role="status" style={noDragStyle}>
			<Tooltip>
				<TooltipTrigger asChild>
					<span className="inline-flex shrink-0 items-center gap-1.5 text-warning" tabIndex={0}>
						<WifiOff className="size-icon-sm" aria-hidden="true" />
						Offline
					</span>
				</TooltipTrigger>
				<TooltipContent className="max-w-72">{hostOfflineReason(host)}{updatedAt ? ` Showing the last saved copy until the host connects.` : ""}</TooltipContent>
			</Tooltip>
			{updatedAt ? <span className="truncate text-muted-foreground">· {`Updated ${formatTimeCompact(new Date(updatedAt).toISOString())}`}</span> : null}
			{action}
		</div>
	);
}

export function HostAwayBanner({ hostId }: { hostId: string }) {
	const host = useShellMaybe()?.remoteHosts?.find((candidate) => candidate.hostId === hostId);
	if (host?.failureReason === "restart") return null;
	return (
		<div className="flex shrink-0 items-center border-b border-border bg-surface px-4 py-2">
			<HostOfflineStatus host={host} label={host?.label ?? hostId} />
		</div>
	);
}
