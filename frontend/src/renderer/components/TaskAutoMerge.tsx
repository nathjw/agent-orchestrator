import { mergeLabels } from "../../../../packages/product-ui/src/task-automation";
import { taskPollInterval } from "../lib/remote-polling";
import { Clock3, GitMerge, Info, Power, TriangleAlert } from "lucide-react";
import { Popover, PopoverContent, PopoverTrigger } from "./ui/popover";
import { InspectorSection } from "@aoagents/product-ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useConnectedHosts } from "../hooks/useHostConnection";
import { clientForSessionHost } from "../lib/host-clients";
import { apiErrorException } from "../lib/api-error-exception";
import { Switch } from "./ui/switch";
import type { components } from "../../api/schema";

const mergeStates = {
  off: { icon: Power, tone: "bg-muted text-muted-foreground", label: mergeLabels.off },
  pending: { icon: Clock3, tone: "bg-working/10 text-working", label: mergeLabels.pending },
  blocked: { icon: TriangleAlert, tone: "bg-warning/10 text-warning", label: mergeLabels.blocked },
  merged: { icon: GitMerge, tone: "bg-status-merged/10 text-status-merged", label: mergeLabels.merged },
} as const satisfies Record<components["schemas"]["TaskAutoMergeResponse"]["state"], unknown>;

function AutoMergeHelp() {
  return (
    <Popover>
      <PopoverTrigger asChild>
        <button type="button" aria-label="About Auto Merge PRs" title="Merge current and future PRs attached to this task after all guards pass, until disabled. The daemon handles merging even when the agent is idle. Separate from GitHub auto-merge." className="rounded p-1 text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">
          <Info aria-hidden="true" className="size-3.5" />
        </button>
      </PopoverTrigger>
      <PopoverContent side="top" align="start" className="max-w-xs p-3 text-xs" aria-label="Auto Merge PRs">
        Merge current and future PRs attached to this task after all guards pass, until disabled. The daemon handles merging even when the agent is idle. Separate from GitHub auto-merge.
      </PopoverContent>
    </Popover>
  );
}

export function TaskAutoMergeField({ value, onChange, disabled, compact = false }: {
  value: boolean;
  onChange: (value: boolean) => void;
  disabled?: boolean;
  compact?: boolean;
}) {
  return (
    <div className="space-y-1 text-xs">
      <div className="flex items-center gap-1">
        <label className="flex items-center gap-2 whitespace-nowrap">
          <input type="checkbox" checked={value} onChange={event => onChange(event.target.checked)} disabled={disabled} />
          Auto Merge PRs
        </label>
        {compact ? <AutoMergeHelp /> : null}
      </div>
      {!compact ? <p className="text-muted-foreground">Merge current and future PRs attached to this task after all guards pass, until disabled. The daemon handles merging even when the agent is idle. Separate from GitHub auto-merge.</p> : null}
    </div>
  );
}

export function TaskAutoMergeEditor({ sessionId, hostId }: { sessionId: string; hostId?: string }) {
  const hosts = useConnectedHosts();
  const connected = !hostId || hosts.includes(hostId);
  const cache = useQueryClient();
  const key = ["task-auto-merge", hostId, sessionId];
  const query = useQuery({
    queryKey: key,
    enabled: connected,
    refetchInterval: () => connected ? taskPollInterval(cache, hostId) : false,
    queryFn: async () => {
      const { data, error } = await clientForSessionHost(hostId).GET(
        "/api/v1/sessions/{sessionId}/auto-merge",
        { params: { path: { sessionId } } },
      );
      if (error) throw apiErrorException(error);
      if (!data) throw new Error("Auto Merge unavailable");
      return data;
    },
  });
  const save = useMutation({
    mutationFn: async (enabled: boolean) => {
      if (!query.data) throw new Error("Auto Merge unavailable");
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
  const status = policy ? mergeStates[policy.state] : undefined;
  const StatusIcon = status?.icon ?? Info;
  return (
    <InspectorSection surface={false} title="Auto Merge PRs">
      <div className="space-y-2">
        {policy ? (
          <>
            <div className="flex min-h-8 items-center justify-between gap-3 py-1">
              <div className="flex min-w-0 items-center gap-1.5">
                <span role="status" className={`inline-flex items-center gap-1.5 rounded-md px-2 py-1 text-2xs font-medium ${status?.tone ?? "bg-muted text-muted-foreground"}`}>
                  <StatusIcon aria-hidden="true" className="size-3.5 shrink-0" />
                  {status ? status.label : policy.state}
                </span>
                <AutoMergeHelp />
              </div>
              <Switch aria-label="Auto Merge PRs" checked={policy.enabled} onCheckedChange={value => save.mutate(value)} disabled={!connected || save.isPending || policy.owner === "queue"} />
            </div>
            <p className="text-xs text-muted-foreground">Merge current and future PRs when all guards pass.</p>
            {policy.reason && (policy.state !== "off" || policy.reason !== "Daemon Auto Merge is off") ? <p className="break-words text-xs text-muted-foreground">{policy.reason}</p> : null}
            {policy.owner === "queue" ? <p className="text-xs text-muted-foreground">Managed by work queue</p> : null}
          </>
        ) : <p className="text-xs text-muted-foreground">{query.isError ? "Auto Merge unavailable" : "Loading Auto Merge…"}</p>}
        {save.isError ? <p role="alert" className="text-xs text-destructive">{save.error.message}</p> : null}
      </div>
    </InspectorSection>
  );
}
