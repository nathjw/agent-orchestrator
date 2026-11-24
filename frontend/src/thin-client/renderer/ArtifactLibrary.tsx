import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import type { components } from "../../api/schema";
import { useHostConnection } from "../../renderer/hooks/useHostConnection";
import { toWorkspaceSession } from "../../renderer/hooks/useWorkspaceQuery";
import { clientForSessionHost } from "../../renderer/lib/host-clients";
import { aoBridge } from "../../renderer/lib/bridge";
import { STANDALONE_WORKSPACE_ID } from "../../renderer/types/workspace";
import { SessionArtifactsView } from "../../renderer/components/SessionArtifactsView";
import { AgentAvatar } from "../../renderer/components/AgentAvatar";
import { Package, ChevronLeft } from "../../renderer/components/app-icons";
import { Button } from "../../renderer/components/ui/button";

type Session = components["schemas"]["ControllersSessionView"];

export function artifactSessionGroups(sessions: Session[]) {
	const parents = sessions.filter((session) => !session.taskParentId);
	return parents
		.map((parent) => ({ parent, agents: sessions.filter((session) => session.taskParentId === parent.id) }))
		.filter(({ parent, agents }) => [parent, ...agents].some((session) => session.artifactFiles?.length))
		.sort(
			(a, b) =>
				Number(b.parent.kind === "orchestrator") - Number(a.parent.kind === "orchestrator") ||
				b.parent.updatedAt.localeCompare(a.parent.updatedAt),
		);
}

/** Retained files are read from their owning host; browsing never resumes agents. */
export function ArtifactLibrary({
	hostId,
	projectId = STANDALONE_WORKSPACE_ID,
}: {
	hostId: string;
	projectId?: string;
}) {
	const connection = useHostConnection(hostId);
	const [selection, setSelection] = useState<{ sessionId: string; path: string; key: number } | null>(null);
	const [search, setSearch] = useState("");
	const query = useQuery({
		queryKey: ["thin-artifact-library", hostId, projectId],
		enabled: Boolean(connection.baseUrl),
		retry: 1,
		refetchInterval: 15000,
		queryFn: async () => {
			const client = clientForSessionHost(hostId);
			const sessions: Session[] = [];
			const pageSize = 200;
			let cursor: string | undefined;
			do {
				const { data, error } = await client.GET("/api/v1/sessions", {
					params: {
						query: {
							...(projectId === STANDALONE_WORKSPACE_ID ? {} : { project: projectId }),
							limit: pageSize,
							cursor,
						},
					},
				});
				if (error) throw new Error(error.message ?? "Unable to load artifacts.");
				const page = data?.sessions ?? [];
				sessions.push(
					...page.filter((session) =>
						projectId === STANDALONE_WORKSPACE_ID ? !session.projectId : session.projectId === projectId,
					),
				);
				cursor = data?.nextCursor;
			} while (cursor);
			// Some daemon versions omit additional agents from the session list.
			const children = await Promise.all(
				sessions
					.filter((session) => session.kind === "worker" && !session.taskParentId && session.projectId)
					.map(async (parent) => {
						const { data, error } = await client.GET("/api/v1/sessions/{sessionId}/task-agents", {
							params: { path: { sessionId: parent.id } },
						});
						if (error) throw new Error(error.message ?? "Unable to load task-agent artifacts.");
						return (data?.agents ?? []).filter(
							(agent) => agent.taskParentId === parent.id && agent.projectId === parent.projectId,
						);
					}),
			);
			const unique = [...new Map([...sessions, ...children.flat()].map((session) => [session.id, session])).values()];
			return Promise.all(
				unique.map(async (session) => ({
					...session,
					artifactFiles: await Promise.all(
						(session.artifactFiles ?? []).map(async (artifact) => ({
							...artifact,
							inlineUrl: undefined,
							rawUrl: artifact.rawUrl
								? await aoBridge.remotes.previewUrl(hostId, session.id, artifact.rawUrl)
								: undefined,
						})),
					),
				})),
			);
		},
	});
	const groups = useMemo(() => artifactSessionGroups(query.data ?? []), [query.data]);
	const selected = query.data?.find((session) => session.id === selection?.sessionId);
	if (!connection.baseUrl) return <p className="p-6 text-muted-foreground">Connect to this host to view artifacts.</p>;
	if (query.isError)
		return (
			<div className="p-6">
				<p role="alert">{query.error.message}</p>
				<Button onClick={() => void query.refetch()}>Try again</Button>
			</div>
		);
	if (selected && selection) {
		const session = { ...toWorkspaceSession(selected, { id: projectId, name: projectId }), hostId };
		return (
			<div className="flex h-full min-h-0 flex-col">
				<div className="flex items-center gap-2 border-b px-4 py-2">
					<Button variant="quiet" size="sm" onClick={() => setSelection(null)}>
						<ChevronLeft />
						All artifacts
					</Button>
					<span className="truncate text-sm text-muted-foreground">{selected.displayName || selected.id}</span>
				</div>
				<div className="min-h-0 flex-1">
					<SessionArtifactsView
						hostId={hostId}
						session={session}
						request={{ key: selection.key, path: selection.path }}
					/>
				</div>
			</div>
		);
	}
	const term = search.trim().toLocaleLowerCase();
	return (
		<div className="h-full overflow-y-auto p-6">
			<header className="mb-6 flex flex-wrap items-center justify-between gap-3">
				<div>
					<h1 className="text-xl font-semibold">Artifacts</h1>
					<p className="mt-1 text-sm text-muted-foreground">
						{projectId === STANDALONE_WORKSPACE_ID
							? "From standalone sessions"
							: "From this project's orchestrator, tasks and agents"}
						, including retained archived sessions.
					</p>
				</div>
				<input
					aria-label="Search artifacts"
					type="search"
					value={search}
					onChange={(event) => setSearch(event.target.value)}
					placeholder="Search artifacts"
					className="rounded-md border bg-transparent px-3 py-1.5 text-sm"
				/>
			</header>
			{query.isPending ? (
				<p className="text-muted-foreground">Loading artifacts…</p>
			) : groups.length === 0 ? (
				<p className="text-muted-foreground">No artifacts yet.</p>
			) : (
				groups.map(({ parent, agents }) => {
					const members = [parent, ...agents]
						.map((session) => ({
							...session,
							artifactFiles: (session.artifactFiles ?? []).filter(
								(file) =>
									!term ||
									`${file.name} ${file.path} ${session.displayName ?? ""} ${parent.displayName ?? ""}`
										.toLocaleLowerCase()
										.includes(term),
							),
						}))
						.filter((session) => session.artifactFiles.length);
					if (!members.length) return null;
					return (
						<section key={parent.id} className="mb-6" aria-label={parent.displayName || parent.id}>
							<h2 className="mb-2 text-base font-medium">
								{parent.kind === "orchestrator" ? "Orchestrator" : parent.displayName || parent.id}
							</h2>
							{members.map((session) => (
								<div key={session.id} className="mb-3 rounded-lg border bg-background p-3">
									<h3 className="mb-2 flex items-center gap-2 text-sm font-medium">
										<AgentAvatar provider={session.harness ?? "unknown"} decorative className="size-4" />
										{session.taskParentId
											? session.displayName || session.id
											: session.kind === "orchestrator"
												? "Orchestrator"
												: projectId === STANDALONE_WORKSPACE_ID
													? "Session"
													: "Lead"}
										{(session.isTerminated || session.taskAgentArchived) && (
											<span className="text-xs font-normal text-muted-foreground">Archived</span>
										)}
									</h3>
									<div className="grid gap-1 sm:grid-cols-2 xl:grid-cols-3">
										{session.artifactFiles.map((file) => (
											<button
												key={file.path}
												className="flex min-w-0 items-center gap-2 rounded-md p-2 text-left text-sm hover:bg-muted"
												onClick={() => setSelection({ sessionId: session.id, path: file.path, key: Date.now() })}
											>
												<Package aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
												<span className="truncate" title={file.path}>
													{file.name || file.path}
												</span>
											</button>
										))}
									</div>
								</div>
							))}
						</section>
					);
				})
			)}
		</div>
	);
}
