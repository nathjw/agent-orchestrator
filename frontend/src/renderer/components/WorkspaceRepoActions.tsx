import { useMutation, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import type { components } from "../../api/schema";
import { apiClient } from "../lib/api-client";
import { apiErrorException } from "../lib/api-error-exception";
import { clientForHost } from "../lib/host-clients";
import { Plus } from "./app-icons";
import { Button } from "./ui/button";

type Props = {
	hostId?: string;
	projectId: string;
	path: string;
	onAdded: (repos: components["schemas"]["Project"]["workspaceRepos"]) => Promise<void>;
};

export function WorkspaceRepoActions({ hostId, projectId, path, onAdded }: Props) {
	const [open, setOpen] = useState(false);
	const client = () => hostId ? clientForHost(hostId) : apiClient;
	const params = { path: { id: projectId } };
	const scan = useQuery({
		queryKey: ["workspace-repo-candidates", hostId, projectId],
		enabled: open,
		staleTime: 0,
		retry: false,
		refetchOnWindowFocus: false,
		queryFn: async () => {
			const { data, error } = await client().GET("/api/v1/projects/{id}/workspace-repos/candidates", { params });
			if (error || !data) throw apiErrorException(error, "Could not scan the workspace.");
			return data.names;
		},
	});
	const add = useMutation({
		mutationFn: async (name: string) => {
			const { data, error } = await client().POST("/api/v1/projects/{id}/workspace-repos", { params, body: { name } });
			if (error || !data) throw apiErrorException(error, "Could not add this repository.");
			return data.project.workspaceRepos;
		},
		onSuccess: async (repos) => {
			await onAdded(repos);
			setOpen(false);
		},
	});

	if (!open) return <div className="settings-row-bar">
		<Button type="button" variant="secondary" size="sm" onClick={() => setOpen(true)}>
			<Plus aria-hidden="true" /> Add repo
		</Button>
	</div>;

	return <>
		<div className="settings-row-bar flex-wrap gap-y-2">
			<p className="min-w-0 flex-1 text-control text-settings-muted [overflow-wrap:anywhere]">
				{scan.isFetching ? "Scanning workspace…" : scan.error ? <span role="alert" className="text-error">{scan.error.message}</span>
					: scan.data?.length ? "New tasks will include the repository. Existing checkouts stay unchanged."
					: <>No repositories available. Clone a standalone Git repository directly inside {path} with at least one commit and an origin remote.</>}
			</p>
			<div className="flex gap-2">
				<Button type="button" size="sm" variant="quiet" disabled={scan.isFetching || add.isPending} onClick={() => {
					add.reset();
					void scan.refetch();
				}}>Rescan</Button>
				<Button type="button" size="sm" variant="secondary" disabled={add.isPending} onClick={() => {
					add.reset();
					setOpen(false);
				}}>Cancel</Button>
			</div>
		</div>
		{add.error && <div className="settings-row-bar text-sm text-error" role="alert">{add.error.message}</div>}
		{!scan.isFetching && !scan.error && scan.data?.map((name) => (
			<div key={name} className="settings-row-bar text-sm">
				<span className="min-w-0 [overflow-wrap:anywhere]">{name}</span>
				<Button type="button" size="sm" variant="secondary" aria-label={`Add ${name}`}
					disabled={add.isPending} onClick={() => add.mutate(name)}>
					{add.isPending && add.variables === name ? "Adding…" : "Add"}
				</Button>
			</div>
		))}
	</>;
}
