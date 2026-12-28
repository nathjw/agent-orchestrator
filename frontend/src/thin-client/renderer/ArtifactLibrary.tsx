import { OpenLibraryArtifact, type ArtifactSelection } from "../../renderer/lib/artifact-inspector-state";
import { noDragStyle, PageTopbar, PageTopbarTitle } from "../../renderer/components/PageTopbar";
import { Fragment, useMemo, useState, useSyncExternalStore, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { useRouter } from "@tanstack/react-router";
import type { components } from "../../api/schema";
import { useHostConnection } from "../../renderer/hooks/useHostConnection";
import { toWorkspaceSession } from "../../renderer/hooks/useWorkspaceQuery";
import { clientForSessionHost, connectionRevisionForHost, subscribeConnectedHosts } from "../../renderer/lib/host-clients";
import { aoBridge } from "../../renderer/lib/bridge";
import { STANDALONE_WORKSPACE_ID } from "../../renderer/types/workspace";
import { ArtifactDownloadButton } from "../../renderer/components/ArtifactDownloadButton";
import { SessionArtifactsView } from "../../renderer/components/SessionArtifactsView";
import { AgentAvatar } from "../../renderer/components/AgentAvatar";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "../../renderer/components/ui/dropdown-menu";
import { Package, ChevronRight, Ellipsis, MessageSquare } from "../../renderer/components/app-icons";
import { Input } from "../../renderer/components/ui/input";
import { Button } from "../../renderer/components/ui/button";
import { useBackNavigation } from "../../renderer/lib/back-navigation";

type Session = components["schemas"]["ControllersSessionView"];

export function artifactOwnerName(session: Session) {
	return session.kind === "orchestrator" ? "Orchestrator" : session.displayName || session.id;
}

export function artifactTranscriptHref(hostId: string, session: Session) {
	const project = session.projectId ? `/project/${encodeURIComponent(session.projectId)}` : "";
	const target = encodeURIComponent(session.taskParentId || session.id);
	const agent = session.taskParentId ? `?agent=${encodeURIComponent(session.id)}` : "";
	return `#/host/${encodeURIComponent(hostId)}${project}/session/${target}${agent}`;
}

export function artifactSessionGroups(
	sessions: Session[],
	{ showArchived = false, search = "" }: { showArchived?: boolean; search?: string } = {},
) {
	const archived = (session: Session) => session.isTerminated || session.taskAgentArchived;
	const term = search.trim().toLocaleLowerCase();
	const withFiles = (session: Session, parent: Session) => ({
		...session,
		artifactFiles: (session.artifactFiles ?? []).filter(
			(file) =>
				!term ||
				`${file.name} ${file.path} ${artifactOwnerName(session)} ${artifactOwnerName(parent)}`
					.toLocaleLowerCase()
					.includes(term),
		),
	});
	return sessions
		.filter((session) => !session.taskParentId && (showArchived || !archived(session)))
		.map((parent) => ({
			parent: withFiles(parent, parent),
			agents: sessions
				.filter((session) => session.taskParentId === parent.id && (showArchived || !archived(session)))
				.map((session) => withFiles(session, parent)),
		}))
		.filter(({ parent, agents }) => [parent, ...agents].some((session) => session.artifactFiles.length))
		.sort(
			(a, b) =>
				Number(b.parent.kind === "orchestrator") - Number(a.parent.kind === "orchestrator") ||
				b.parent.updatedAt.localeCompare(a.parent.updatedAt),
		);
}

/** Retained files are read from their owning host; browsing never resumes agents. */
export function ArtifactLibrary(props: Parameters<typeof HostLibrary>[0]) {
	return <HostLibrary key={JSON.stringify([props.hostId, props.projectId, props.owner, props.path])} {...props} />;
}

function HostLibrary({
	hostId,
	projectId = STANDALONE_WORKSPACE_ID,
	owner,
	path,
}: {
	hostId: string;
	projectId?: string;
	owner?: string;
	path?: string;
}) {
	const connection = useHostConnection(hostId);
	const revision = useSyncExternalStore(subscribeConnectedHosts, () => connectionRevisionForHost(hostId));
	const router = useRouter();
	const [selection, setSelection] = useState<{ sessionId: string; artifact?: ArtifactSelection; key: number } | null>(() =>
		owner ? { sessionId: owner, artifact: path ? { path, projectId } : undefined, key: Date.now() } : null,
	);
	useBackNavigation(selection !== null, () => setSelection(null), -1);
	const [search, setSearch] = useState("");
	const [showArchived, setShowArchived] = useState(false);
	const query = useQuery({
		queryKey: ["thin-artifact-library", hostId, projectId, connection.baseUrl, revision],
		enabled: Boolean(connection.baseUrl),
		retry: 1,
		refetchInterval: 15000,
		queryFn: async ({ signal }) => {
			const client = clientForSessionHost(hostId);
			const sessions: Session[] = [];
			const pageSize = 200;
			let cursor: string | undefined;
			do {
				const { data, error } = await client.GET("/api/v1/sessions", { signal,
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
			// The session list excludes children. Fetch each task’s roster, including archived agents.
			const children = await Promise.all(
				sessions
					.filter((session) => session.kind === "worker" && !session.taskParentId)
					.map(async (parent) => {
						const { data, error } = await client.GET("/api/v1/sessions/{sessionId}/task-agents", { signal,
							params: { path: { sessionId: parent.id } },
						});
						if (error) throw new Error(error.message ?? "Unable to load task-agent artifacts.");
						return (data?.agents ?? []).filter(
							(agent) => agent.taskParentId === parent.id && (agent.projectId ?? "") === (parent.projectId ?? ""),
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
	const groups = useMemo(
		() => artifactSessionGroups(query.data ?? [], { showArchived, search }),
		[query.data, showArchived, search],
	);
	const selected = query.data?.find((session) => session.id === selection?.sessionId);
	const openOverview = (session: Session) => setSelection({ sessionId: session.id, key: Date.now() });
	const transcript = (session: Session) => (
		<a
			href={artifactTranscriptHref(hostId, session)}
			onClick={(event) => {
				if (event.defaultPrevented || event.button !== 0 || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
				event.preventDefault();
				router.history.push(artifactTranscriptHref(hostId, session).slice(1));
			}}
			aria-label={`View transcript for ${artifactOwnerName(session)}`}
			title={`View transcript for ${artifactOwnerName(session)}`}
			className="inline-flex shrink-0 items-center gap-1.5 rounded px-2 py-1 text-caption text-muted-foreground hover:bg-raised hover:text-foreground"
		>
			<MessageSquare aria-hidden="true" className="size-3.5" />
			<span className="whitespace-nowrap @max-[24rem]/crumbs:hidden">View transcript</span>
		</a>
	);
	const topbar = <PageTopbar lead={<PageTopbarTitle as="h1" icon={<Package className="size-4 shrink-0" />}>Artifacts</PageTopbarTitle>} />;
	if (!connection.baseUrl) return <>{topbar}<p className="p-6 text-muted-foreground">Connect to this host to view artifacts.</p></>;
	if (query.isError)
		return (
			<>
				{topbar}
				<div className="p-6">
					<p role="alert">{query.error.message}</p>
					<Button onClick={() => void query.refetch()}>Try again</Button>
				</div>
			</>
		);
	if (selected && selection) {
		const session = {
			...toWorkspaceSession(selected, { id: projectId, name: projectId }),
			title: artifactOwnerName(selected),
			hostId,
		};
		const parent = selected.taskParentId ? query.data?.find((item) => item.id === selected.taskParentId) : undefined;
		const destinations = [
			{ id: "library", label: "Artifacts", open: () => setSelection(null) },
			...(parent ? [parent, selected] : [selected]).map(owner => ({
				id: `session-${owner.id}`,
				label: artifactOwnerName(owner),
				open: () => openOverview(owner),
			})),
		];
		// Editing adds Save and Cancel beside the nav. Use the width left for
		// breadcrumbs so sidebar resizing and fullscreen changes work too.
		const breadcrumb = (file?: ReactNode) => (
			<nav style={noDragStyle} aria-label="Artifact breadcrumbs" className="@container/crumbs flex min-w-0 flex-1 items-center gap-1 text-sm">
				<div className={file ? "contents @max-[30rem]/crumbs:hidden" : "contents"}>
					{destinations.map(({ id, label, open }, index) => (
						<Fragment key={id}>
							{index > 0 && <ChevronRight aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground" />}
							<Button variant="quiet" size="sm" className={index ? "min-w-0 shrink" : undefined} title={label} onClick={open}>
								<span className="truncate">{label}</span>
							</Button>
						</Fragment>
					))}
				</div>
				{file && (
					<>
						<DropdownMenu>
							<DropdownMenuTrigger asChild>
								<Button variant="quiet" size="icon-sm" className="hidden @max-[30rem]/crumbs:inline-flex" aria-label="Artifact navigation" title="Artifact navigation">
									<Ellipsis aria-hidden="true" />
								</Button>
							</DropdownMenuTrigger>
							<DropdownMenuContent align="start">
								{destinations.map(({ id, label, open }) => (
									<DropdownMenuItem key={id} onSelect={open}><span className="truncate">{label}</span></DropdownMenuItem>
								))}
							</DropdownMenuContent>
						</DropdownMenu>
						<ChevronRight aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground" />
						{file}
					</>
				)}
				<span className="ml-auto shrink-0">{transcript(selected)}</span>
			</nav>
		);
		return (
			<OpenLibraryArtifact.Provider value={(sessionId, artifact) => setSelection({ sessionId, artifact, key: selection.key + 1 })}>
				<SessionArtifactsView
					key={`${selected.id}:${selection.key}`}
					hostId={hostId}
					session={session}
					request={selection.artifact ? { ...selection.artifact, key: selection.key } : undefined}
					renderBreadcrumb={breadcrumb}
				/>
			</OpenLibraryArtifact.Provider>
		);
	}
	const files = (session: Session) => (
		<div className="grid gap-1 sm:grid-cols-2 xl:grid-cols-3">
			{session.artifactFiles?.map((file) => (
				<div key={file.path} className="flex min-w-0 items-center">
				<button
					type="button"
					className="flex min-w-0 flex-1 items-center gap-2 rounded-lg px-2 py-2 text-left text-sm hover:bg-raised"
					onClick={() => setSelection({ sessionId: session.id, artifact: { path: file.path, artifactId: file.id, projectId }, key: Date.now() })}
				>
					<Package aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
					<span className="truncate" title={file.path}>
						{file.name || file.path}
					</span>
				</button>
				<ArtifactDownloadButton hostId={hostId} sessionId={session.id} path={file.path} name={file.name || file.path} />
				</div>
			))}
		</div>
	);
	const heading = (session: Session, child = false) => {
		const Heading = child ? "h3" : "h2";
		return (
			<div className="mb-2 flex min-w-0 items-center justify-between gap-2">
				<Heading className="flex min-w-0 items-center gap-2 text-sm font-medium">
					<AgentAvatar provider={session.harness ?? "unknown"} decorative className="size-4 shrink-0" />
					<button
						type="button"
						className="truncate rounded hover:underline"
						onClick={() => openOverview(session)}
						title={`Artifacts from ${artifactOwnerName(session)}`}
					>
						{artifactOwnerName(session)}
					</button>
					{(session.isTerminated || session.taskAgentArchived) && (
						<span className="text-caption font-normal text-muted-foreground">Archived</span>
					)}
				</Heading>
				{transcript(session)}
			</div>
		);
	};
	return (
		<>
			{topbar}
			<div className="min-h-0 flex-1 overflow-y-auto p-6">
				<div className="mb-6 flex flex-wrap items-center justify-between gap-4">
					<p className="text-sm text-muted-foreground">
						{projectId === STANDALONE_WORKSPACE_ID
							? "From standalone sessions"
							: "From this project's orchestrator, tasks and agents"}
					</p>
					<div className="flex flex-wrap items-center gap-4">
						<label className="inline-flex cursor-pointer items-center gap-2 whitespace-nowrap text-sm text-muted-foreground">
							<input
								type="checkbox"
								checked={showArchived}
								onChange={(event) => setShowArchived(event.target.checked)}
								className="size-3.5 accent-primary"
							/>
							Show archived
						</label>
						<Input
							aria-label="Search artifacts"
							type="search"
							value={search}
							onChange={(event) => setSearch(event.target.value)}
							placeholder="Search artifacts"
							className="w-56"
						/>
					</div>
				</div>
				{query.isPending ? (
					<p className="text-muted-foreground">Loading artifacts…</p>
				) : groups.length === 0 ? (
					<p className="text-muted-foreground">{search.trim() ? "No matching artifacts." : "No artifacts to show."}</p>
				) : (
					groups.map(({ parent, agents }) => (
						<section key={parent.id} aria-label={artifactOwnerName(parent)} className="mb-6 rounded-xl bg-surface p-4">
							{heading(parent)}
							{files(parent)}
							{agents.length > 0 && (
								<div className="ml-2 mt-4 space-y-4 border-l border-border pl-4">
									{agents.map((agent) => (
										<section key={agent.id} aria-label={artifactOwnerName(agent)}>
											{heading(agent, true)}
											{files(agent)}
										</section>
									))}
								</div>
							)}
						</section>
					))
				)}
			</div>
		</>
	);
}
