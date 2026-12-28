import { OpenLibraryArtifact, type ArtifactSelection } from "../lib/artifact-inspector-state";
import { artifactSelection } from "../lib/artifact-reference";
import { ChevronRight, Package } from "lucide-react";
import { Dialog, DialogContent, DialogTitle } from "./ui/dialog";
import { ArtifactVersionPreview } from "./ArtifactHistory";
import { createContext, useContext, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import type { components } from "../../api/schema";
import { clientForSessionHost } from "../lib/host-clients";
import { useConnectedHosts } from "../hooks/useHostConnection";
import { useArtifactReference } from "../lib/use-artifact-reference";
import { useUiStore } from "../stores/ui-store";
import { sessionUiKey } from "../lib/hosts";
import { ChatImageViewerScope } from "./chat/ChatImage";
import { ArtifactLinkMedia } from "./chat/ArtifactLinkMedia";
import { ArtifactDownloadButton } from "./ArtifactDownloadButton";
import {
	resultEntries,
	evidenceGroups,
	SUPPORT_PREVIEW_LIMIT,
	resultReferenceKey,
	type ResultReference,
} from "../../../../packages/shared/artifacts/results";

type Workflow = components["schemas"]["DomainTaskWorkflow"];
const Results = createContext<Workflow | undefined>(undefined);
export const useTaskResults = () => useContext(Results);
export function useResultWorkflow(sessionId: string, hostId?: string) {
	const hosts = useConnectedHosts();
	const connected = Boolean(hostId && hosts.includes(hostId));
	return useQuery({
		queryKey: ["task-results", hostId, sessionId],
		enabled: connected,
		retry: false,
		refetchInterval: connected ? 5000 : false,
		queryFn: async () => {
			const { data, error } = await clientForSessionHost(hostId).GET("/api/v1/sessions/{sessionId}/workflow", {
				params: { path: { sessionId } },
			});
			if (error) throw new Error(error.message);
			return data.task;
		},
	});
}
export function TaskResultsProvider({ sessionId, hostId, children }: { sessionId: string; hostId?: string; children: ReactNode }) {
	if (!hostId) return <>{children}</>;
	return (
		<ConnectedTaskResultsProvider sessionId={sessionId} hostId={hostId}>
			{children}
		</ConnectedTaskResultsProvider>
	);
}
function ConnectedTaskResultsProvider({ sessionId, hostId, children }: { sessionId: string; hostId: string; children: ReactNode }) {
	const query = useResultWorkflow(sessionId, hostId);
	return <Results.Provider value={query.data}>{children}</Results.Provider>;
}
export function ChatTaskResults({ hostId }: { hostId?: string }) {
	const task = useTaskResults();
	if (!hostId || !task) return null;
	const { current, history } = resultEntries(task.planningResults ?? []);
	if (!current.length && !history.length) return null;
	return (
		<button
			type="button"
			className="flex h-9 min-w-0 shrink-0 items-center gap-2 border-b px-3 text-xs text-muted-foreground hover:bg-accent hover:text-accent-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
			data-chat-find-exclude=""
			data-excerpt-exclude=""
			onClick={() => {
				useUiStore.getState().openInspectorResults(sessionUiKey(task.taskId, hostId));
			}}
		>
			<Package aria-hidden="true" className="size-3.5 shrink-0" />
			<span className="min-w-0 flex-1 truncate text-left font-medium">
				{current.length ? (current.length === 1 ? `${current.length} primary result` : `${current.length} primary results`) : `Result history (${history.length})`}
			</span>
			{" "}
			<span className="shrink-0">View in inspector</span>
			<ChevronRight aria-hidden="true" className="size-3.5 shrink-0" />
		</button>
	);
}
export function InspectorTaskResults({ sessionId, hostId }: { sessionId: string; hostId?: string }) {
	const query = useResultWorkflow(sessionId, hostId);
	return hostId && query.data ? <TaskResults key={`${hostId}:${sessionId}`} task={query.data} hostId={hostId} /> : null;
}
/** Full result hierarchy for the inspector; Chat links here through a compact bar. */
export function TaskResults({ task, hostId }: { task: Workflow; hostId: string }) {
	const { current, history } = resultEntries(task.planningResults ?? []);
	if (!current.length && !history.length) return null;
	const entry = (value: (typeof current)[number], historical = false) => (
		<article key={`${value.result.id}:${resultReferenceKey(value.reference)}`} className="min-w-0 space-y-2 rounded-md border p-3">
			<div className="text-xs text-muted-foreground">
				{historical ? "Historical result" : "Primary result"}
				{" · "}
				{value.result.presentationOnly ? "Presented" : "Delivered"}
			</div>
			{!value.result.presentationOnly && value.result.summary && <p className="text-sm text-muted-foreground">{value.result.summary}</p>}
			<ResultCard reference={value.reference} hostId={hostId} taskId={task.taskId} primary />
			{!!value.reference.supporting?.length && <Evidence references={value.reference.supporting} hostId={hostId} taskId={task.taskId} />}
		</article>
	);
	return (
		<ChatImageViewerScope>
			<section
				aria-label="Task results"
				className="max-h-[60vh] shrink-0 space-y-2 overflow-y-auto p-3"
				data-chat-find-exclude=""
				data-excerpt-exclude=""
			>
				<div className="flex flex-wrap justify-between gap-2 text-sm">
					<strong>Results</strong>
					<span className="text-xs text-muted-foreground">
						{`Task: ${task.lifecycle}`}
						{task.outputReady ? ` · Output ready` : ""}
					</span>
				</div>
				{current.map((value) => entry(value))}
				{!!history.length && (
					<details>
						<summary className="cursor-pointer text-sm">{`Result history (${history.length})`}</summary>
						<div className="space-y-2 pt-2">{history.map((value) => entry(value, true))}</div>
					</details>
				)}
			</section>
		</ChatImageViewerScope>
	);
}
function Evidence({ references, hostId, taskId }: { references: ResultReference[]; hostId: string; taskId: string }) {
	const [expanded, setExpanded] = useState(false);
	const render = (refs: ResultReference[]) =>
		evidenceGroups(refs).map(({ label, references: group }) => (
			<section key={label} aria-label={label}>
				<h4 className="mb-1 text-xs font-medium text-muted-foreground">{label}</h4>
				<div className="grid grid-cols-2 gap-2">
					{group.map((ref) => (
						<ResultCard key={resultReferenceKey(ref)} reference={ref} hostId={hostId} taskId={taskId} />
					))}
				</div>
			</section>
		));
	return (
		<div className="space-y-2">
			{render(references.slice(0, SUPPORT_PREVIEW_LIMIT))}
			{references.length > SUPPORT_PREVIEW_LIMIT && (
				<div>
					<button
						type="button"
						className="text-left text-xs underline"
						aria-expanded={expanded}
						onClick={() => setExpanded((value) => !value)}
					>
						{`Show all evidence (${references.length})`}
					</button>
					<div hidden={!expanded} className="space-y-2 pt-2">
						{render(references.slice(SUPPORT_PREVIEW_LIMIT))}
					</div>
				</div>
			)}
		</div>
	);
}
function ResultCard({
	reference: ref,
	hostId,
	taskId,
	primary = false,
}: {
	reference: ResultReference;
	hostId: string;
	taskId: string;
	primary?: boolean;
}) {
	if (ref.kind === "artifact") return <ArtifactResult reference={ref} hostId={hostId} primary={primary} />;
	if (ref.kind === "proposal") return <ProposalResult reference={ref} hostId={hostId} />;
	const sessionId = ref.sessionId || taskId;
	const href = `#/host/${encodeURIComponent(hostId)}${ref.projectId ? `/project/${encodeURIComponent(ref.projectId)}` : ""}/session/${encodeURIComponent(taskId)}${sessionId !== taskId ? `?agent=${encodeURIComponent(sessionId)}` : ""}`;
	return (
		<div className="rounded border p-2 text-sm">
			<a className="underline" href={href} onClick={() => useUiStore.getState().requestChatMessageFocus(sessionUiKey(sessionId, hostId), ref.reference, "")}>
				{ref.caption || "Conversation answer"}
			</a>
			<div className="text-xs text-muted-foreground">
				{sessionId} · Saved response
			</div>
		</div>
	);
}
function ProposalResult({ reference: ref, hostId }: { reference: ResultReference; hostId: string }) {
	const query = useQuery({
		queryKey: ["result-proposal", hostId, ref.projectId, ref.reference],
		retry: false,
		queryFn: async () => {
			const { data, error } = await clientForSessionHost(hostId).GET("/api/v1/projects/{projectId}/work-queue/items/{itemId}", {
				params: { path: { projectId: ref.projectId!, itemId: ref.reference } },
			});
			if (error) throw new Error(error.message);
			return data.item;
		},
	});
	return (
		<div className="rounded border p-2 text-sm">
			<a
				className="underline"
				href={`#/host/${encodeURIComponent(hostId)}/project/${encodeURIComponent(ref.projectId!)}/queue?item=${encodeURIComponent(ref.reference)}`}
			>
				{ref.caption || query.data?.title || ref.reference}
			</a>
			<div className="text-xs text-muted-foreground">
				{ref.reference} ·{" "}
				{query.data
					? query.data.draft
						? "Draft · Requires human approval"
						: query.data.state
					: query.isError
						? "Unavailable"
						: "Loading proposal"}{" "}
				· {ref.sessionId}
			</div>
		</div>
	);
}
function ArtifactResult({ reference: ref, hostId, primary }: { reference: ResultReference; hostId: string; primary: boolean }) {
	const { resolution, artifact, contentUrl, retry } = useArtifactReference({
		hostId,
		projectId: ref.projectId,
		sessionId: ref.sessionId!,
		kind: "artifact",
		path: ref.reference,
		artifactId: ref.artifactId,
		savedVersion: ref.version || undefined,
		savedFingerprint: ref.fingerprint,
	});
	const resource = resolution.status === "resolved" ? resolution.resource : undefined;
	const openLibrary = useContext(OpenLibraryArtifact);
	const openArtifact = (selection: ArtifactSelection) => {
		if (openLibrary) openLibrary(ref.sessionId!, selection);
		else useUiStore.getState().requestWorkspaceFileOpen(ref.sessionId!, selection.path, hostId, selection);
	};
	const open = () => {
		// Verified metadata survives a pruned saved version; never fall back to the authored path.
		if (artifact) openArtifact({ projectId: ref.projectId, path: artifact.path, artifactId: artifact.id });
	};
	const [versionOpen, setVersionOpen] = useState(false);
	const label = ref.caption || artifact?.name || ref.reference;
	const link = (
		<button type="button" disabled={!resource} className="text-left text-sm font-medium underline disabled:no-underline" onClick={() => (ref.version ? setVersionOpen(true) : open())}>
			{label}
		</button>
	);
	return (
		<div className="min-w-0 space-y-1">
			{ref.version && resource && (
				<Dialog open={versionOpen} onOpenChange={setVersionOpen}>
					<DialogContent className="flex h-[80vh] max-w-4xl flex-col" aria-describedby={undefined}>
						<DialogTitle>
							{label} · {`Saved version ${ref.version}`}
						</DialogTitle>
						<ArtifactVersionPreview
							kind={artifact?.kind}
							projectId={resource.projectId}
							artifactId={resource.artifactId}
							savedFingerprint={ref.fingerprint}
							rawUrl={contentUrl}
							hostId={hostId}
							path={resource.path}
							sessionId={ref.sessionId!}
							version={ref.version}
							restoring={false}
							onBack={() => {
								setVersionOpen(false);
								open();
							}}
						/>
					</DialogContent>
				</Dialog>
			)}
			{resolution.status === "resolved" && contentUrl ? (
				<ArtifactLinkMedia
					compact={!primary}
					previewHeight={220}
					resource={resolution.resource}
					artifact={artifact}
					contentUrl={contentUrl}
					label={label}
					standalone={primary || resolution.resource.mediaType === "image"}
					onOpen={() => openArtifact(artifactSelection(resolution.resource))}
				>
					{link}
				</ArtifactLinkMedia>
			) : (
				<>
					{link}
					<button type="button" className="ml-1 text-xs" onClick={retry}>
						Preview unavailable · Retry
					</button>
				</>
			)}
			<div className="flex flex-wrap items-center gap-1 text-xs text-muted-foreground">
				<span>
					{ref.sessionId} · {ref.version ? `Saved version ${ref.version}` : "Live document"}
				</span>
				<button type="button" disabled={!artifact} className="underline disabled:no-underline" onClick={open}>
					View latest
				</button>
				{resource && <ArtifactDownloadButton
					hostId={hostId}
					sessionId={ref.sessionId!}
					path={resource.path}
					version={ref.version || undefined}
					name={label}
				/>}
			</div>
		</div>
	);
}
