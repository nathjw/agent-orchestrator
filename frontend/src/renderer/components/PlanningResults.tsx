import { useTranslation } from "react-i18next";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { InspectorSection } from "@aoagents/product-ui";
import { Button } from "./ui/button";
import { useSwitchToImplementation } from "../hooks/useSwitchToImplementation";
import { useTaskWorkflow } from "../hooks/useTaskWorkflow";
import { taskProgress } from "../lib/task-presentation";
import { sessionNavigateTarget } from "../lib/navigate-to-session";
import { resolveResourceReference } from "../lib/artifact-reference";
import { referenceOwnerQuery, useReferenceConnection } from "../lib/use-artifact-reference";
import { LOCAL_HOST, sessionUiKey } from "../lib/hosts";
import { useUiStore } from "../stores/ui-store";
import type { WorkspaceSession } from "../types/workspace";

function PlanningArtifactLink({ sessionId, projectId, hostId, artifactId, path }: {
	sessionId: string; projectId: string; hostId?: string; artifactId?: string; path: string;
}) {
	const { t } = useTranslation();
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
		? resolveResourceReference({ ...owner, kind: "artifact", path, artifactId }, metadata.data?.artifactFiles)
		: undefined;
	if (result?.status !== "resolved") return <span role="status" className="text-muted-foreground">
		{path} · {t(artifactId && connection && metadata.isPending ? "session.statusChecking" : "artifactLink.unavailable")}
	</span>;
	return <Link {...sessionNavigateTarget(projectId, sessionId, hostId)} className="break-all text-primary underline" onClick={event => {
		event.stopPropagation();
		useUiStore.getState().requestWorkspaceFileOpen(sessionId, result.resource.path, hostId, "artifact");
	}}>{path}</Link>;
}

export function PlanningResults({ session, compact = false }: { session: WorkspaceSession; compact?: boolean }) {
	const { t } = useTranslation();
	const query = useTaskWorkflow(session.id, session.hostId);
	const switchWorkflow = useSwitchToImplementation(session);
	const results = query.data?.planningResults ?? [];
	const visibleResults = compact ? results.slice(0, 1) : results;
	const content = <div className="space-y-2 text-xs" aria-label={t("taskPresentation.planningResults")}>
		<p className="font-medium">{taskProgress(session, query.data, t)}</p>
		{!compact && switchWorkflow ? <>
			<Button type="button" size="sm" variant="secondary" disabled={switchWorkflow.disabled} onClick={switchWorkflow.onSelect}>
				{switchWorkflow.label}
			</Button>
			{switchWorkflow.description ? <p className="text-muted-foreground">{switchWorkflow.description}</p> : null}
		</> : null}
		{query.isError ? <p role="status" className="text-warning">{t("taskPresentation.resultsUnavailable")}</p> : null}
		{visibleResults.map(result => <div key={result.id} className="space-y-1">
			<p className="break-words">{result.summary}</p>
			{!result.current ? <p className="text-muted-foreground">{t("taskPresentation.previousResult")}</p> : null}
			<ul className="space-y-1">{(compact ? result.references.slice(0, 3) : result.references).map((reference, index) => {
				const sessionId = reference.sessionId ?? session.id;
				const projectId = reference.projectId ?? session.workspaceId;
				const label = reference.kind === "artifact" ? reference.reference : reference.kind === "proposal" ? t("taskPresentation.proposal", {id:reference.reference}) : t("taskPresentation.conversation");
				return <li key={index}>{reference.kind === "artifact" ? (
					<PlanningArtifactLink sessionId={sessionId} projectId={projectId} hostId={session.hostId} artifactId={reference.artifactId} path={reference.reference}/>
				) : reference.kind === "proposal" && session.hostId ? (
					<Link to="/host/$hostId/project/$projectId/queue" params={{ hostId: session.hostId, projectId }} search={{item:reference.reference}} className="text-primary underline" onClick={event => event.stopPropagation()}>{label}</Link>
				) : <Link {...sessionNavigateTarget(projectId, sessionId, session.hostId)} className="break-all text-primary underline" onClick={event => {
					event.stopPropagation();
					if (reference.kind === "response") useUiStore.getState().requestChatMessageFocus(sessionUiKey(sessionId, session.hostId), reference.reference, "");
				}}>{label}</Link>}</li>;
			})}</ul>
		</div>)}
        {compact && (results.length > 1 || (results[0]?.references.length ?? 0) > 3) ? <Link {...sessionNavigateTarget(session.workspaceId, session.id, session.hostId)} className="text-primary underline" onClick={event => event.stopPropagation()}>{t("taskPresentation.allResults")}</Link> : null}
	</div>;
	return compact ? <div className="border-t border-border px-3 py-2.5">{content}</div> : <InspectorSection title={t("taskPresentation.planningResults")}>{content}</InspectorSection>;
}
