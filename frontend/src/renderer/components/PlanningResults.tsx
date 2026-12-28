import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { InspectorSection } from "@aoagents/product-ui";
import { Button } from "./ui/button";
import { useSwitchToImplementation } from "../hooks/useSwitchToImplementation";
import { useTaskWorkflow } from "../hooks/useTaskWorkflow";
import { taskProgress } from "../lib/task-presentation";
import { sessionNavigateTarget } from "../lib/navigate-to-session";
import { artifactSelection, resolveResourceReference } from "../lib/artifact-reference";
import { referenceOwnerQuery, useReferenceConnection } from "../lib/use-artifact-reference";
import { LOCAL_HOST, sessionUiKey } from "../lib/hosts";
import { useUiStore } from "../stores/ui-store";
import type { WorkspaceSession } from "../types/workspace";

function PlanningArtifactLink({ sessionId, projectId, hostId, artifactId, path, savedVersion, savedFingerprint }: {
	sessionId: string; projectId: string; hostId?: string; artifactId?: string; path: string; savedVersion?: number; savedFingerprint?: string;
}) {
	const owner = { sessionId, projectId, hostId: hostId ?? LOCAL_HOST };
	const connection = useReferenceConnection(owner.hostId);
	const metadata = useQuery({
		...referenceOwnerQuery(owner, connection),
		enabled: Boolean(artifactId && connection),
		refetchInterval: artifactId && connection ? 5000 : false,
	});
	// A saved delivery names an identity. Never resolve a missing ID by its old
	// path: that path may now belong to a different registered artifact.
	const result = artifactId && connection && !metadata.isError
		? resolveResourceReference({ ...owner, kind: "artifact", path, artifactId, savedVersion, savedFingerprint }, metadata.data?.artifactFiles)
		: undefined;
	if (result?.status !== "resolved") return <span role="status" className="text-muted-foreground">
		{path} · {artifactId && connection && metadata.isPending ? "Checking…" : "Artifact unavailable"}
	</span>;
	return <Link {...sessionNavigateTarget(projectId, sessionId, hostId)} className="break-all text-primary underline" onClick={event => {
		event.stopPropagation();
		useUiStore.getState().requestWorkspaceFileOpen(sessionId, result.resource.path, hostId, artifactSelection(result.resource));
	}}>{path}</Link>;
}

export function PlanningResults({ session, compact = false }: { session: WorkspaceSession; compact?: boolean }) {
	const query = useTaskWorkflow(session.id, session.hostId);
	const switchWorkflow = useSwitchToImplementation(session);
	const results = query.data?.planningResults ?? [];
	const visibleResults = compact ? results.slice(0, 1) : results;
	const content = <div className="space-y-2 text-xs" aria-label="Planning results">
		<p className="font-medium">{taskProgress(session, query.data)}</p>
		{!compact && switchWorkflow ? <>
			<Button type="button" size="sm" variant="secondary" disabled={switchWorkflow.disabled} onClick={switchWorkflow.onSelect}>
				{switchWorkflow.label}
			</Button>
			{switchWorkflow.description ? <p className="text-muted-foreground">{switchWorkflow.description}</p> : null}
		</> : null}
		{query.isError ? <p role="status" className="text-warning">Results refresh unavailable</p> : null}
		{visibleResults.map(result => <div key={result.id} className="space-y-1">
			<p className="break-words">{result.summary}</p>
			{!result.current ? <p className="text-muted-foreground">Previous result</p> : null}
			<ul className="space-y-1">{(compact ? result.references.slice(0, 3) : result.references).map((reference, index) => {
				const sessionId = reference.sessionId ?? session.id;
				const projectId = reference.projectId ?? session.workspaceId;
				const label = reference.kind === "artifact" ? reference.reference : reference.kind === "proposal" ? `Proposal ${reference.reference}` : "Conversation result";
				return <li key={index}>{reference.kind === "artifact" ? (
					<PlanningArtifactLink sessionId={sessionId} projectId={projectId} hostId={session.hostId} artifactId={reference.artifactId} path={reference.reference} savedVersion={reference.version || undefined} savedFingerprint={reference.fingerprint} />
				) : reference.kind === "proposal" && session.hostId ? (
					<Link to="/host/$hostId/project/$projectId/queue" params={{ hostId: session.hostId, projectId }} search={{item:reference.reference}} className="text-primary underline" onClick={event => event.stopPropagation()}>{label}</Link>
				) : <Link {...sessionNavigateTarget(projectId, sessionId, session.hostId)} className="break-all text-primary underline" onClick={event => {
					event.stopPropagation();
					if (reference.kind === "response") useUiStore.getState().requestChatMessageFocus(sessionUiKey(sessionId, session.hostId), reference.reference, "");
				}}>{label}</Link>}</li>;
			})}</ul>
		</div>)}
        {compact && (results.length > 1 || (results[0]?.references.length ?? 0) > 3) ? <Link {...sessionNavigateTarget(session.workspaceId, session.id, session.hostId)} className="text-primary underline" onClick={event => event.stopPropagation()}>View all results</Link> : null}
	</div>;
	return compact ? <div className="border-t border-border px-3 py-2.5">{content}</div> : <InspectorSection title="Planning results">{content}</InspectorSection>;
}
