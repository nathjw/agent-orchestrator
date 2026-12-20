import type { UpdateNavigation } from "./IdleDetails";
import { useState, type FormEvent } from "react";
import { aoBridge } from "../../renderer/lib/bridge";
import type { DaemonHost } from "./daemon-updates";
import { DaemonUpdateControls } from "./DaemonUpdate";
import { requestRemoteHostsRefresh } from "./useHosts";
import { Button } from "../../renderer/components/ui/button";
import { Input } from "../../renderer/components/ui/input";
import { MoreVertical, Square } from "../../renderer/components/app-icons";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "../../renderer/components/ui/dropdown-menu";
import { useAgentStopStore } from "../../renderer/stores/agent-stop-store";

export function HostsForm({ hosts, navigation, onSaved, embedded = false }: { hosts: DaemonHost[]; navigation?: UpdateNavigation; onSaved: () => void; embedded?: boolean }) {
	const [label, setLabel] = useState("");
	const [url, setUrl] = useState("");
	const [password, setPassword] = useState("");
	const [busy, setBusy] = useState(false);
	const [error, setError] = useState("");
	const [editing, setEditing] = useState<DaemonHost>();
	const reset = () => {
		setLabel("");
		setUrl("");
		setPassword("");
		setEditing(undefined);
	};
	const save = async (event: FormEvent) => {
		event.preventDefault();
		setBusy(true);
		setError("");
		try {
			const health = editing
				? await aoBridge.remotes.update(editing.url, {
						label: label.trim(),
						url: url.trim(),
						...(password ? { password } : {}),
					})
				: await aoBridge.remotes.add({ label: label.trim(), url: url.trim(), password });
			if (health === "device-limit")
				throw new Error(
					"This host has reached its device limit. Revoke an unused device on the host with ao remote-host devices revoke <id>. " +
					"If you used a one-time code, run ao remote-host pair on the host and enter the new code before trying again.",
				);
			if (health !== "online")
				throw new Error(`Host connection: ${health}. Check the address, SSH forward, and pairing credential.`);
			reset();
			requestRemoteHostsRefresh();
			onSaved();
		} catch (cause) {
			setError(cause instanceof Error ? cause.message : "Could not save this host.");
		} finally {
			setBusy(false);
		}
	};
	return (
		<section className={`flex max-w-2xl flex-col gap-5${embedded ? "" : " p-6"}`}>
			<div>
				{!embedded && <h1 className="text-xl font-semibold">Remote hosts</h1>}
				<p className="mt-2 text-sm text-muted-foreground">
					Connect to an upstream AO host using its address through your existing SSH forward and a pairing code or
					password.
				</p>
			</div>
			{hosts.map((host) => (
				<div className="flex flex-wrap items-center gap-3 rounded-lg border border-border p-3" key={host.hostId}>
					<div className="min-w-0 flex-1">
						<strong>{host.label}</strong>
						<div className="truncate text-sm text-muted-foreground">
							{host.url} · {host.failureReason === "restart" ? "reconnecting" : host.status}
						</div>
					</div>
					<Button
						variant="quiet"
						onClick={() => {
							setEditing(host);
							setLabel(host.label);
							setUrl(host.url);
							setPassword("");
						}}
					>
						Edit
					</Button>
					<Button
						variant="quiet"
						onClick={async () => {
							if (!window.confirm(`Forget ${host.label}? Its remote sessions will keep running.`)) return;
							try {
								await aoBridge.remotes.remove(host.url);
								requestRemoteHostsRefresh();
							} catch (cause) {
								setError(String(cause));
							}
						}}
					>
						Forget
					</Button>
					<DropdownMenu><DropdownMenuTrigger asChild><Button variant="quiet" size="icon-sm" aria-label={`Actions for ${host.label}`}><MoreVertical aria-hidden="true" /></Button></DropdownMenuTrigger>
						<DropdownMenuContent align="end"><DropdownMenuItem disabled={host.status !== "connected"} onSelect={() => useAgentStopStore.getState().request({ scope: "host", hostId: host.hostId, label: host.label })}><Square aria-hidden="true" />Stop all host agents</DropdownMenuItem></DropdownMenuContent>
					</DropdownMenu>
					{host.updates && <DaemonUpdateControls host={host} navigation={navigation} updates={host.updates} />}
				</div>
			))}
			<form className="flex flex-col gap-3" onSubmit={(event) => void save(event)}>
				<label className="text-sm">
					Name
					<Input
						autoComplete="off"
						value={label}
						onChange={(event) => setLabel(event.target.value)}
						required
						placeholder="ASB"
					/>
				</label>
				<label className="text-sm">
					Address
					<Input
						autoComplete="off"
						value={url}
						onChange={(event) => setUrl(event.target.value)}
						required
						placeholder="http://127.0.0.1:3011"
					/>
				</label>
				<label className="text-sm">
					{editing ? "New pairing credential (leave blank to keep)" : "Pairing code or password"}
					<Input
						autoComplete="new-password"
						type="password"
						value={password}
						onChange={(event) => setPassword(event.target.value)}
						required={!editing}
					/>
				</label>
				<div className="flex gap-2">
					<Button type="submit" disabled={busy}>
						{busy ? "Connecting…" : editing ? "Save host" : "Add host"}
					</Button>
					{editing && (
						<Button variant="quiet" type="button" onClick={reset}>
							Cancel
						</Button>
					)}
				</div>
				{error && (
					<p className="text-sm text-destructive" role="alert">
						{error}
					</p>
				)}
			</form>
		</section>
	);
}
