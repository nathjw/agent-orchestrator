import { MemoryManagerButton } from "./MemoryManager";
import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Info } from "lucide-react";
import { Popover, PopoverContent, PopoverTrigger } from "./ui/popover";
import { Input } from "./ui/input";
import { Button } from "./ui/button";
import { useSettings } from "../hooks/useSettings";
import { clientForHost, clientForSessionHost } from "../lib/host-clients";
import { apiErrorMessage } from "../lib/api-client";

export function MemoryOptIn({ value, onChange, directory, harness, disabled, source }: {
	value: boolean;
	onChange: (value: boolean) => void;
	directory?: string;
	source?: "host" | "project";
	harness: string;
	disabled?: boolean;
}) {
	if (harness === "claude-code") return null;
	const help = source ? `Load AO memory guidance and MEMORY.md from the ${source} memory folder in each new conversation. File access uses the agent’s permissions.`
		: directory ? `Load memory guidance and MEMORY.md from ${directory}. File access uses the agent’s permissions.`
		: "The memory directory needs to be configured in this host’s Session defaults or project settings.";
	return <div className="flex items-center gap-1 text-xs">
		<label className="flex items-center gap-2 whitespace-nowrap has-disabled:text-muted-foreground">
			<input type="checkbox" checked={value} disabled={disabled || (!directory && !source && !value)} onChange={event => onChange(event.target.checked)} />
			Use memories
		</label>
		<Popover>
			<PopoverTrigger asChild>
				<button type="button" aria-label="About memories" title={help} className="rounded p-1 text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">
					<Info aria-hidden="true" className="size-3.5" />
				</button>
			</PopoverTrigger>
			<PopoverContent
				onEscapeKeyDown={event => event.stopPropagation()}
				onKeyDown={event => { if (event.key === "Escape") event.stopPropagation(); }}
				side="top" align="start" className="max-w-xs p-3 text-xs"
			>{help}</PopoverContent>
		</Popover>
	</div>;
}

export function HostMemoryDirectory({ hostId, connected }: { hostId: string; connected: boolean }) {
	const { settings } = useSettings(hostId, connected);
	const cache = useQueryClient();
	const [draft, setDraft] = useState<string>();
	const save = useMutation({
		mutationFn: async () => {
			const { error } = await clientForHost(hostId).PATCH("/api/v1/settings/memory-directory", {
				body: { memoryDirectory: (draft ?? settings?.memoryDirectory ?? "").trim() },
			});
			if (error) throw error;
		},
		onSuccess: async () => {
			await cache.invalidateQueries({ queryKey: ["settings", hostId] });
			setDraft(undefined);
		},
	});
	return <section className="space-y-2" aria-label="Memories">
		<h2 className="text-sm font-semibold">Memories</h2>
		<div className="settings-grouped-rows">
			<div className="settings-content-row space-y-2">
				<label htmlFor="host-memory-directory" className="block text-sm">Memory folder on this host</label>
				<div className="flex gap-2">
					<Input
						id="host-memory-directory" placeholder="Absolute folder path on this host"
						value={draft ?? settings?.memoryDirectory ?? ""} onChange={event => setDraft(event.target.value)}
						disabled={!connected || !settings || save.isPending}
					/>
					<Button variant="secondary" disabled={!connected || !settings || draft === undefined || save.isPending} onClick={() => save.mutate()}>Save</Button>
				</div>
				{save.error && <p role="alert" className="text-sm text-error">{apiErrorMessage(save.error)}</p>}
				<p className="text-control leading-relaxed text-settings-muted">
					Choose an existing folder for Markdown memories and a MEMORY.md index. Projects can override it.
					With a folder configured, new sessions and work items use memories by default. You can turn them off before starting.
					Claude Code uses its own memory support.
				</p>
				<MemoryManagerButton hostId={hostId} disabled={!connected || !settings?.memoryDirectory} />
			</div>
		</div>
	</section>;
}

/** Resolves memory availability on the selected daemon, including project overrides. */
export function ConfigMemoryOptIn({ hostId, projectId, directory, defaultEnabled = false, ...props }: {
	hostId?: string;
	projectId?: string;
	directory?: string;
	defaultEnabled?: boolean;
	value?: boolean | null;
	onChange: (value: boolean) => void;
	harness: string;
	disabled?: boolean;
}) {
	const { settings } = useSettings(hostId);
	const project = useQuery({
		queryKey: ["project", hostId, projectId],
		enabled: Boolean(projectId),
		queryFn: async () => {
			const { data, error } = await clientForSessionHost(hostId).GET("/api/v1/projects/{id}", {
				params: { path: { id: projectId! } },
			});
			if (error) throw error;
			return data?.status === "ok" && !("resolveError" in data.project) ? data.project : undefined;
		},
	});
	const resolved = directory || project.data?.config?.memoryDirectory || settings?.memoryDirectory;
	return <MemoryOptIn {...props} directory={resolved} value={props.value ?? (defaultEnabled && Boolean(resolved))} />;
}
