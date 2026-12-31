import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Button } from "../../renderer/components/ui/button";
import { clientForHost } from "../../renderer/lib/host-clients";
import { apiErrorException } from "../../renderer/lib/api-error-exception";
import { apiErrorMessage } from "../../renderer/lib/api-client";
import { errorDetails } from "../../renderer/lib/error-details";
import { ErrorDetails } from "../../renderer/components/ErrorDetails";
import { remoteWorkspaceQueryKey } from "../../renderer/hooks/useWorkspaceQuery";
import { useUiStore } from "../../renderer/stores/ui-store";

const archivedProjectsKey = (hostId: string) => ["thin-archived-projects", hostId];

export function useArchivedProjects(hostId: string, enabled: boolean) {
	return useQuery({
		queryKey: archivedProjectsKey(hostId), enabled, retry: false, staleTime: 0,
		queryFn: async ({ signal }) => {
			const { data, error } = await clientForHost(hostId).GET("/api/v1/projects/archived", { signal });
			if (error) throw apiErrorException(error);
			return data?.projects ?? [];
		},
	});
}

export function Archive({ hostId, hostLabel, connected }: { hostId: string; hostLabel: string; connected: boolean }) {
	const cache = useQueryClient();
	const [query, setQuery] = useState("");
	const projects = useArchivedProjects(hostId, connected);
	const restore = useMutation({ mutationFn: async (id: string) => {
		const { error } = await clientForHost(hostId).POST("/api/v1/projects/{id}/restore", { params: { path: { id } } });
		if (error) throw apiErrorException(error);
	}, onSuccess: async () => {
		await Promise.all([cache.invalidateQueries({ queryKey: archivedProjectsKey(hostId) }), cache.invalidateQueries({ queryKey: remoteWorkspaceQueryKey(hostId) })]);
		useUiStore.getState().showGlobalToast("Project restored", "Its sessions remain archived. Restore the sessions you want to resume.", "success");
	} });
	return <div className="mx-auto flex w-full max-w-5xl flex-col gap-5 p-6">
		<div><h1 className="text-xl font-semibold">Archive</h1><p className="mt-2 text-sm text-muted-foreground">Archived work on {hostLabel}.</p></div>
		<section className="rounded-lg border border-border p-4">
			<h2 className="font-medium">Tasks and sessions</h2>
			<p className="my-2 text-sm text-muted-foreground">Browse, read and restore archived tasks and general sessions. Restore an archived project first to access its sessions here. Native conversation availability and retention determine whether an agent can resume.</p>
			<Button disabled={!connected} onClick={() => useUiStore.getState().openArchive({ hostId })}>Browse archived sessions</Button>
		</section>
		<section className="flex flex-col gap-3">
			<h2 className="font-medium">Projects and workspaces</h2>
			<p className="text-sm text-muted-foreground">Restoring keeps the original configuration and repositories. Existing sessions stay archived until restored separately. Configured project automation can run again.</p>
			<input className="rounded-md border border-input bg-background p-2 text-sm" aria-label="Search archived projects" placeholder="Search archived projects" value={query} onChange={(event) => setQuery(event.target.value)} />
			{!connected && <p role="status">Connect to this host to browse its archive.</p>}
			{projects.isPending && connected && <p role="status">Loading archived projects…</p>}
			{projects.isError && <div role="alert" className="rounded-md border border-destructive/40 p-3"><p>{apiErrorMessage(projects.error)}</p><Button variant="quiet" onClick={() => void projects.refetch()}>Retry</Button></div>}
			{restore.isError && <div role="alert" className="rounded-md border border-destructive/40 p-3"><p>{apiErrorMessage(restore.error)}</p><ErrorDetails details={errorDetails(restore.error)} /></div>}
			{projects.data?.filter((project) => `${project.name}\n${project.path}`.toLowerCase().includes(query.trim().toLowerCase())).map((project) => <div key={project.id} className="flex items-center justify-between gap-3 rounded-lg border border-border p-4">
				<div className="min-w-0"><p className="font-medium">{project.name}</p><p className="break-all text-xs text-muted-foreground">{project.path}</p>
					{project.folderMissing && <p className="mt-1 text-xs text-warning">Original folder is missing. Registration can be restored; reconnect its files before starting agents.</p>}</div>
				<Button disabled={!connected || restore.isPending} onClick={() => restore.mutate(project.id)} aria-label={`Restore ${project.name}`}>{restore.isPending && restore.variables === project.id ? "Restoring…" : "Restore"}</Button>
			</div>)}
			{projects.data?.length === 0 && <p className="text-sm text-muted-foreground">No archived projects on this host.</p>}
		</section>
	</div>;
}
