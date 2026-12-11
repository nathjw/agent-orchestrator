import { MemoryManagerButton } from "./MemoryManager";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Info } from "lucide-react";
import { Popover, PopoverContent, PopoverTrigger } from "./ui/popover";
import { Input } from "./ui/input";
import { Button } from "./ui/button";
import { useSettings } from "../hooks/useSettings";
import { clientForHost, clientForSessionHost } from "../lib/host-clients";
import { apiErrorMessage } from "../lib/api-client";

export function MemoryOptIn({ value, onChange, directory, harness, disabled }: {
	value: boolean;
	onChange: (value: boolean) => void;
	directory?: string;
	harness: string;
	disabled?: boolean;
}) {
	const { t } = useTranslation();
	if (harness === "claude-code") return null;
	const help = directory ? t("memories.configured", { directory }) : t("memories.required");
	return <div className="flex items-center gap-1 text-xs">
		<label className="flex items-center gap-2 whitespace-nowrap has-disabled:text-muted-foreground">
			<input type="checkbox" checked={value} disabled={disabled || (!directory && !value)} onChange={event => onChange(event.target.checked)} />
			{t("memories.use")}
		</label>
		<Popover>
			<PopoverTrigger asChild>
				<button type="button" aria-label={t("memories.info")} title={help} className="rounded p-1 text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">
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
	const { t } = useTranslation();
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
	return <section className="space-y-3" aria-label={t("memories.title")}>
		<h2 className="font-medium">{t("memories.title")}</h2>
		<p className="text-sm text-muted-foreground">{t("memories.hostHelp")}</p>
		<div className="flex gap-2">
			<Input
				aria-label={t("memories.folder")} placeholder={t("memories.placeholder")}
				value={draft ?? settings?.memoryDirectory ?? ""} onChange={event => setDraft(event.target.value)}
				disabled={!connected || !settings || save.isPending}
			/>
			<Button variant="secondary" disabled={!connected || !settings || draft === undefined || save.isPending} onClick={() => save.mutate()}>{t("files.saveFile")}</Button>
		</div>
		<MemoryManagerButton hostId={hostId} disabled={!connected || !settings?.memoryDirectory} />
		{save.error && <p role="alert" className="text-sm text-error">{apiErrorMessage(save.error)}</p>}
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
