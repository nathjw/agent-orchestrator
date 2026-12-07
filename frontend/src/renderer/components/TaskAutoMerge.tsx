import { Info } from "lucide-react";
import { Popover, PopoverContent, PopoverTrigger } from "./ui/popover";
import { InspectorSection } from "@aoagents/product-ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { useConnectedHosts } from "../hooks/useHostConnection";
import { clientForSessionHost } from "../lib/host-clients";
import { apiErrorException } from "../lib/api-error-exception";

export function TaskAutoMergeField({ value, onChange, disabled, compact = false }: {
  value: boolean;
  onChange: (value: boolean) => void;
  disabled?: boolean;
  compact?: boolean;
}) {
  const { t } = useTranslation();
  return (
    <div className="space-y-1 text-xs">
      <div className="flex items-center gap-1">
        <label className="flex items-center gap-2 whitespace-nowrap">
          <input type="checkbox" checked={value} onChange={event => onChange(event.target.checked)} disabled={disabled} />
          {t("taskAutoMerge.label")}
        </label>
        {compact ? (
          <Popover>
            <PopoverTrigger asChild>
              <button type="button" aria-label={t("taskAutoMerge.info")} title={t("taskAutoMerge.scope")} className="rounded p-1 text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">
                <Info aria-hidden="true" className="size-3.5" />
              </button>
            </PopoverTrigger>
            <PopoverContent side="top" align="start" className="max-w-xs p-3 text-xs" aria-label={t("taskAutoMerge.label")}>
              {t("taskAutoMerge.scope")}
            </PopoverContent>
          </Popover>
        ) : null}
      </div>
      {!compact ? <p className="text-muted-foreground">{t("taskAutoMerge.scope")}</p> : null}
    </div>
  );
}

export function TaskAutoMergeEditor({ sessionId, hostId }: { sessionId: string; hostId?: string }) {
  const { t } = useTranslation();
  const hosts = useConnectedHosts();
  const connected = !hostId || hosts.includes(hostId);
  const cache = useQueryClient();
  const key = ["task-auto-merge", hostId, sessionId];
  const query = useQuery({
    queryKey: key,
    enabled: connected,
    refetchInterval: connected ? 2000 : false,
    queryFn: async () => {
      const { data, error } = await clientForSessionHost(hostId).GET(
        "/api/v1/sessions/{sessionId}/auto-merge",
        { params: { path: { sessionId } } },
      );
      if (error) throw apiErrorException(error);
      if (!data) throw new Error(t("taskAutoMerge.unavailable"));
      return data;
    },
  });
  const save = useMutation({
    mutationFn: async (enabled: boolean) => {
      if (!query.data) throw new Error(t("taskAutoMerge.unavailable"));
      const { data, error } = await clientForSessionHost(hostId).PUT(
        "/api/v1/sessions/{sessionId}/auto-merge",
        {
          params: { path: { sessionId: query.data.taskId } },
          body: { enabled, revision: query.data.revision },
        },
      );
      if (error) throw apiErrorException(error);
      return data;
    },
    onSuccess: data => cache.setQueryData(key, data),
    onError: () => { void query.refetch(); },
  });
  const policy = query.data;
  return (
    <InspectorSection surface={false} title={t("taskAutoMerge.label")}>
      <div className="space-y-2">
        {policy ? (
          <>
            <TaskAutoMergeField value={policy.enabled} onChange={value => save.mutate(value)} disabled={!connected || save.isPending || policy.owner === "queue"} />
            <p className="text-xs" role="status">{policy.state}: {policy.reason}</p>
            {policy.owner === "queue" ? <p className="text-xs text-muted-foreground">{t("taskAutoMerge.queueOwner")}</p> : null}
          </>
        ) : <p className="text-xs text-muted-foreground">{t(query.isError ? "taskAutoMerge.unavailable" : "taskAutoMerge.loading")}</p>}
        {save.isError ? <p role="alert" className="text-xs text-destructive">{save.error.message}</p> : null}
      </div>
    </InspectorSection>
  );
}
