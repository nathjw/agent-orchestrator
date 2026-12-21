import type { UpdateNavigation } from "./IdleDetails";
import { useState, type FormEvent, type ReactElement } from "react";
import { aoBridge } from "../../renderer/lib/bridge";
import type { DaemonHost } from "./daemon-updates";
import { DaemonUpdateControls } from "./DaemonUpdate";
import { requestRemoteHostsRefresh } from "./useHosts";
import { Button } from "../../renderer/components/ui/button";
import { Input } from "../../renderer/components/ui/input";
import { MoreVertical, Plus, Server, Square, Trash2 } from "../../renderer/components/app-icons";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "../../renderer/components/ui/dropdown-menu";
import { useAgentStopStore } from "../../renderer/stores/agent-stop-store";
import {
	Dialog, DialogContent, DialogDescription, DialogTitle, DialogTrigger,
	settingsDialogBodyClass, settingsDialogContentClass, settingsDialogFooterClass, settingsDialogHeaderClass,
} from "../../renderer/components/ui/dialog";

export function HostEditor({ host, onSaved, children }: {
	host?: DaemonHost;
	onSaved: () => void;
	children: ReactElement;
}) {
	const [open, setOpen] = useState(false);
	const [busy, setBusy] = useState(false);
	const [error, setError] = useState("");
	// Keep the original address and label stable across background host refreshes.
	const [editing, setEditing] = useState<Pick<DaemonHost, "url" | "label">>();
	const changeOpen = (next: boolean) => {
		if (busy) return;
		if (next) {
			setEditing(host && { url: host.url, label: host.label });
			setError("");
		}
		setOpen(next);
	};
	const save = async (event: FormEvent<HTMLFormElement>) => {
		event.preventDefault();
		if (busy) return;
		const fields = new FormData(event.currentTarget);
		const label = String(fields.get("label")).trim();
		const url = String(fields.get("url")).trim();
		const password = String(fields.get("password"));
		if (!label || !url) {
			setError("Enter a name and address.");
			return;
		}
		setBusy(true);
		setError("");
		try {
			const health = editing
				? await aoBridge.remotes.update(editing.url, {
						label,
						url,
						...(password ? { password } : {}),
					})
				: await aoBridge.remotes.add({ label, url, password });
			if (health === "device-limit")
				throw new Error(
					"This host has reached its device limit. Revoke an unused device on the host with ao remote-host devices revoke <id>. " +
					"If you used a one-time code, run ao remote-host pair on the host and enter the new code before trying again.",
				);
			if (health !== "online")
				throw new Error(`Host connection: ${health}. Check the address, SSH forward, and pairing credential.`);
			setOpen(false);
			requestRemoteHostsRefresh();
			onSaved();
		} catch (cause) {
			setError(cause instanceof Error ? cause.message : "Could not save this host.");
		} finally {
			setBusy(false);
		}
	};
	return (
		<Dialog open={open} onOpenChange={changeOpen}>
			<DialogTrigger asChild>{children}</DialogTrigger>
			<DialogContent className={`${settingsDialogContentClass} max-w-md`} showCloseButton={!busy}>
				<div className={`${settingsDialogHeaderClass} pr-12`}>
					<DialogTitle className="settings-dialog-title truncate" title={editing?.label}>
						{editing ? `Edit ${editing.label}` : "Add remote host"}
					</DialogTitle>
					<DialogDescription>
						{editing ? "Leave the code or password blank to keep the saved pairing."
							: "Use the address shown by the host or the local address of your SSH forward."}
					</DialogDescription>
				</div>
				<form className="flex min-h-0 flex-col" onSubmit={save}>
					<div className={settingsDialogBodyClass}>
						<label className="grid gap-1.5 text-sm font-medium">
							Name
							<Input name="label" autoComplete="off" defaultValue={editing?.label} required
								placeholder="Workstation" readOnly={busy} className="font-normal focus:border-ring" />
						</label>
						<label className="grid gap-1.5 text-sm font-medium">
							Address
							<Input name="url" autoComplete="off" defaultValue={editing?.url} required
								placeholder="http://127.0.0.1:3011" readOnly={busy} className="font-normal focus:border-ring" />
						</label>
						<label className="grid gap-1.5 text-sm font-medium">
							{editing ? "New pairing code or password (optional)" : "Pairing code or password"}
							<Input name="password" autoComplete="new-password" type="password" required={!editing}
								readOnly={busy} className="font-normal focus:border-ring" />
						</label>
						{error && <p className="wrap-anywhere text-sm text-destructive" role="alert">{error}</p>}
					</div>
					<div className={settingsDialogFooterClass}>
						<Button variant="quiet" type="button" disabled={busy} onClick={() => changeOpen(false)}>Cancel</Button>
						<Button type="submit" disabled={busy}>
							{busy ? "Connecting…" : editing ? "Save changes" : "Add host"}
						</Button>
					</div>
				</form>
			</DialogContent>
		</Dialog>
	);
}

export function HostsForm({ hosts, navigation, onSaved }: {
	hosts: DaemonHost[];
	navigation?: UpdateNavigation;
	onSaved: () => void;
}) {
	const [error, setError] = useState("");
	const forget = async (host: DaemonHost) => {
		if (!window.confirm(`Forget ${host.label}? Its remote sessions will keep running.`)) return;
		setError("");
		try {
			await aoBridge.remotes.remove(host.url);
			requestRemoteHostsRefresh();
		} catch (cause) {
			setError(String(cause));
		}
	};
	return (
		<section className="flex flex-col gap-3">
			<div className="flex flex-wrap items-center justify-between gap-3">
				<p className="text-sm text-muted-foreground">
					{hosts.length ? "Hosts paired with this desktop" : "Pair a host to see its projects and sessions."}
				</p>
				<HostEditor onSaved={onSaved}>
					<Button><Plus aria-hidden="true" />Add host</Button>
				</HostEditor>
			</div>
			{error && <p className="text-sm text-destructive" role="alert">{error}</p>}
			{hosts.map((host) => (
				<div className="flex flex-wrap items-center gap-3 rounded-lg border border-border p-3" key={host.hostId}>
					<Server aria-hidden="true" className="size-5 text-muted-foreground" />
					<div className="min-w-0 flex-1 basis-40">
						<div className="flex flex-wrap items-center gap-x-3 gap-y-1">
							<strong className="wrap-anywhere text-sm font-semibold">{host.label}</strong>
							<span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
								<span className={`size-1.5 rounded-full ${host.status === "connected" ? "bg-success" : "bg-muted-foreground"}`} />
								{host.failureReason === "restart" ? "reconnecting" : host.status}
							</span>
						</div>
						<div className="truncate text-sm text-muted-foreground" title={host.url}>{host.url}</div>
					</div>
					<div className="ml-auto flex items-center gap-1">
						<HostEditor host={host} onSaved={onSaved}>
							<Button variant="secondary" size="sm" aria-label={`Edit ${host.label}`}>Edit</Button>
						</HostEditor>
						<DropdownMenu>
							<DropdownMenuTrigger asChild>
								<Button variant="quiet" size="icon-sm" aria-label={`Actions for ${host.label}`}>
									<MoreVertical aria-hidden="true" />
								</Button>
							</DropdownMenuTrigger>
							<DropdownMenuContent align="end">
								<DropdownMenuItem disabled={host.status !== "connected"}
									onSelect={() => useAgentStopStore.getState().request({ scope: "host", hostId: host.hostId, label: host.label })}>
									<Square aria-hidden="true" />Stop all host agents
								</DropdownMenuItem>
								<DropdownMenuSeparator />
								<DropdownMenuItem variant="destructive" onSelect={() => void forget(host)}>
									<Trash2 aria-hidden="true" />Forget host
								</DropdownMenuItem>
							</DropdownMenuContent>
						</DropdownMenu>
					</div>
					{host.updates && <DaemonUpdateControls host={host} navigation={navigation} updates={host.updates} />}
				</div>
			))}
		</section>
	);
}
