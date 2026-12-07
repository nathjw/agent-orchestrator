import { useTranslation } from "react-i18next";
import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { InspectorSection } from "@aoagents/product-ui";
import type { components } from "../../api/schema";
import { clientForSessionHost } from "../lib/host-clients";
import { apiErrorException } from "../lib/api-error-exception";
import { useConnectedHosts } from "../hooks/useHostConnection";
import { ProductExternalLink } from "./ProductExternalLink";

type Workflow = components["schemas"]["DomainTaskWorkflow"];

export function ReviewTargetDetails({ task, compact = false }: { task: Workflow; compact?: boolean }) {
  const { t } = useTranslation();
  const target = task.reviewTarget;
  const attempt = task.reviewRequests?.[0];
  if (!target) return <span className="text-xs text-muted-foreground">{t("taskReview.none")}</span>;
  const status = attempt?.status ?? "pending";
  return <div className="space-y-1 text-xs" data-testid="review-target">
    <div><strong>{t("taskReview.target")}</strong> · <ProductExternalLink href={target.prUrl}>#{target.number} {target.title}</ProductExternalLink></div>
    <p>{t(status === "completed" ? "taskReview.completed" : status === "running" ? "taskReview.running" : status === "failed" ? "taskReview.failed" : status === "cancelled" ? "taskReview.cancelled" : "taskReview.pending")}{status === "completed" && attempt?.result?.verdict === "changes_requested" ? ` · ${t("taskReview.changes")}` : ""}</p>
    <p className="text-muted-foreground">{t(status === "completed" ? "taskReview.reviewedHead" : "taskReview.targetHead", { sha: attempt?.targetSha.slice(0, 12) ?? "—" })}</p>
    {attempt && target.headSha !== attempt.targetSha ? <p>{t("taskReview.changed")}</p> : null}
    {!compact && attempt ? <>
      <p>{attempt.publish ? (attempt.result?.githubReviewId ? t("taskReview.verified") : t("taskReview.publicationPending")) : t("taskReview.internal")}</p>
      {attempt.error || attempt.publicationError ? <p role="alert">{attempt.error || attempt.publicationError}</p> : null}
      {attempt.result?.body ? <details><summary>{t("chat.messageRow.report")}</summary><p className="mt-2 whitespace-pre-wrap break-words">{attempt.result.body}</p></details> : null}
      {attempt.publicationId ? <p>{t("taskReview.publicationId", { id: attempt.publicationId })}</p> : null}
      <p className="text-muted-foreground">{t("taskReview.explanation")}</p>
    </> : null}
  </div>;
}

export function TaskReviewTarget({ sessionId, hostId, compact = false, live = true }: { sessionId: string; hostId?: string; compact?: boolean; live?: boolean }) {
  const { t } = useTranslation();
  const hosts = useConnectedHosts();
  const connected = !hostId || hosts.includes(hostId);
  const cache = useQueryClient();
  const key = ["task-review-target", hostId, sessionId];
  const [pr, setPR] = useState("");
  const [publish, setPublish] = useState(true);
  const query = useQuery({
    queryKey: key,
    enabled: connected && live,
    refetchInterval: connected && live ? 5000 : false,
    queryFn: async () => {
      const { data, error } = await clientForSessionHost(hostId).GET("/api/v1/sessions/{sessionId}/workflow", { params: { path: { sessionId } } });
      if (error) throw apiErrorException(error);
      return data.task;
    },
  });
  const request = useMutation({
    mutationFn: async () => {
      const { error } = await clientForSessionHost(hostId).POST("/api/v1/sessions/{sessionId}/reviews/trigger", {
        params: { path: { sessionId } },
        body: { requestId: crypto.randomUUID(), prUrl: query.data?.reviewTarget?.prUrl ?? pr, publish },
      });
      if (error) throw apiErrorException(error);
    },
    onSuccess: () => cache.invalidateQueries({ queryKey: key }),
  });
  const content = query.data ? <ReviewTargetDetails task={query.data} compact={compact} /> : <span className="text-xs text-muted-foreground">{t(query.isError ? "taskReview.unavailable" : "taskReview.loading")}</span>;
  if (compact) return content;
  const active = query.data?.reviewRequests?.some(attempt => attempt.status === "pending" || attempt.status === "running");
  return <InspectorSection title={t("taskReview.title")}>
    {content}
    {query.data?.lifecycle === "open" && !active ? <form className="mt-2 space-y-2 text-xs" onSubmit={event => { event.preventDefault(); request.mutate(); }}>
      {!query.data.reviewTarget ? <label className="block">{t("taskReview.url")}<input className="mt-1 w-full rounded border bg-background p-2" aria-label={t("taskReview.url")} value={pr} onChange={event => setPR(event.target.value)} required /></label> : null}
      <label className="flex items-center gap-2"><input type="checkbox" checked={publish} onChange={event => setPublish(event.target.checked)} />{t("taskReview.publish")}</label>
      <button className="rounded border px-2 py-1 disabled:opacity-50" disabled={!connected || request.isPending || (!query.data.reviewTarget && !pr.trim())}>{t(query.data.reviewTarget ? "taskReview.again" : "taskReview.attach")}</button>
      {request.error ? <p role="alert">{request.error.message}</p> : null}
    </form> : null}
  </InspectorSection>;
}
