import { useTranslation } from "react-i18next";
import { Link } from "@tanstack/react-router";
import { InspectorSection } from "@aoagents/product-ui";
import { useTaskWorkflow } from "../hooks/useTaskWorkflow";
import { taskProgress } from "../lib/task-presentation";
import { sessionNavigateTarget } from "../lib/navigate-to-session";
import { sessionUiKey } from "../lib/hosts";
import { useUiStore } from "../stores/ui-store";
import type { WorkspaceSession } from "../types/workspace";

export function PlanningResults({ session, compact = false }: { session: WorkspaceSession; compact?: boolean }) {
	const { t } = useTranslation();
	const query = useTaskWorkflow(session.id, session.hostId);
	const results = query.data?.planningResults ?? [];
	const visibleResults = compact ? results.slice(0, 1) : results;
	const content = <div className="space-y-2 text-xs" aria-label={t("taskPresentation.planningResults")}>
		<p className="font-medium">{taskProgress(session, query.data, t)}</p>
		{query.isError ? <p role="status" className="text-warning">{t("taskPresentation.resultsUnavailable")}</p> : null}
		{visibleResults.map(result => <div key={result.id} className="space-y-1">
			<p className="break-words">{result.summary}</p>
			{!result.current ? <p className="text-muted-foreground">{t("taskPresentation.previousResult")}</p> : null}
			<ul className="space-y-1">{(compact ? result.references.slice(0, 3) : result.references).map((reference, index) => {
				const sessionId = reference.sessionId ?? session.id;
				const projectId = reference.projectId ?? session.workspaceId;
				const label = reference.kind === "artifact" ? reference.reference : reference.kind === "proposal" ? t("taskPresentation.proposal", {id:reference.reference}) : t("taskPresentation.conversation");
				return <li key={index}>{reference.kind === "proposal" && session.hostId ? (
					<Link to="/host/$hostId/project/$projectId/queue" params={{ hostId: session.hostId, projectId }} search={{item:reference.reference}} className="text-primary underline" onClick={event => event.stopPropagation()}>{label}</Link>
				) : <Link {...sessionNavigateTarget(projectId, sessionId, session.hostId)} className="break-all text-primary underline" onClick={event => {
					event.stopPropagation();
					if (reference.kind === "artifact") useUiStore.getState().requestWorkspaceFileOpen(sessionId, reference.reference, session.hostId, "artifact");
					if (reference.kind === "response") useUiStore.getState().requestChatMessageFocus(sessionUiKey(sessionId, session.hostId), reference.reference, "");
				}}>{label}</Link>}</li>;
			})}</ul>
		</div>)}
        {compact && (results.length > 1 || (results[0]?.references.length ?? 0) > 3) ? <Link {...sessionNavigateTarget(session.workspaceId, session.id, session.hostId)} className="text-primary underline" onClick={event => event.stopPropagation()}>{t("taskPresentation.allResults")}</Link> : null}
	</div>;
	return compact ? <div className="border-t border-border px-3 py-2.5">{content}</div> : <InspectorSection title={t("taskPresentation.planningResults")}>{content}</InspectorSection>;
}
