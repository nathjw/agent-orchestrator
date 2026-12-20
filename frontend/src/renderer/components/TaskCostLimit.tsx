import { taskPollInterval } from "../lib/remote-polling";
import { InspectorSection } from "@aoagents/product-ui";
import { useConnectedHosts } from "../hooks/useHostConnection";
import { workspaceQueryKeyForHost } from "../hooks/useWorkspaceQuery";
import { useEffect, useId, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { clientForSessionHost } from "../lib/host-clients";
import { apiErrorException } from "../lib/api-error-exception";
import { Button } from "./ui/button";
import { Input } from "./ui/input";

/** One whole-dollar input, shared by creation and editing surfaces. */
export function TaskCostLimitField({
  value,
  onChange,
  onValidityChange,
  disabled,
  compact = false,
  inline = false,
  hideLabel = false,
  label,
}: {
  value: number | null | undefined;
  onChange: (value: number | null) => void;
  onValidityChange?: (valid: boolean) => void;
  disabled?: boolean;
  compact?: boolean;
  inline?: boolean;
  hideLabel?: boolean;
  label?: string;
}) {
  const id = useId();
  const [text, setText] = useState(value == null ? "" : String(value));
  useEffect(() => {
    setText(value == null ? "" : String(value));
  }, [value]);
  const [unlimited, setUnlimited] = useState(value == null);
  useEffect(() => {
    setUnlimited(value == null);
  }, [value]);
  const valid =
    unlimited || (/^\d+$/.test(text) && Number(text) <= 1_000_000_000);
  useEffect(() => {
    onValidityChange?.(valid);
  }, [valid, onValidityChange]);
  return (
    <div
      className={
        compact
          ? "shrink-0 space-y-1 text-xs text-muted-foreground"
          : "space-y-2 text-sm"
      }
    >
      <label
        htmlFor={id}
        className={compact || inline || hideLabel ? "sr-only" : "font-medium"}
      >
        {label ?? "Maximum task cost (USD)"}
      </label>
      <div
        className={
          compact
            ? "flex h-7 items-center gap-1 px-2"
            : "flex items-center gap-3"
        }
      >
        {inline ? (
          <span aria-hidden="true" className="shrink-0">
            {label ?? "Maximum task cost (USD)"}
          </span>
        ) : null}
        {compact ? (
          <span aria-hidden="true" className="whitespace-nowrap">
            Max cost
          </span>
        ) : !inline ? (
          <span aria-hidden="true">$</span>
        ) : null}
        <Input
          id={id}
          className={
            compact
              ? "h-7 w-20 rounded-lg bg-transparent px-2 text-xs hover:bg-muted/50 focus:bg-input/50 disabled:opacity-100"
              : inline
                ? "h-8 w-28 shrink-0"
                : undefined
          }
          inputMode="numeric"
          value={text}
          disabled={disabled || unlimited}
          aria-invalid={!valid}
          placeholder={compact ? "USD" : "Whole dollars"}
          onChange={(event) => {
            const next = event.target.value.replace(/^\$/, "");
            setText(next);
            if (/^\d+$/.test(next) && Number(next) <= 1_000_000_000)
              onChange(Number(next));
          }}
        />
        <label className="flex items-center gap-2 whitespace-nowrap">
          <input
            type="checkbox"
            className={compact ? "size-3 accent-primary" : undefined}
            checked={unlimited}
            disabled={disabled}
            onChange={(event) => {
              setUnlimited(event.target.checked);
              if (event.target.checked) {
                onChange(null);
              } else {
                setText("10");
                onChange(10);
              }
            }}
          />
          Unlimited
        </label>
      </div>
      {!valid ? (
        <p role="alert" className="text-xs text-error">
          Enter a whole dollar amount from 0 to 1,000,000,000.
        </p>
      ) : null}
    </div>
  );
}

export function TaskCostLimitEditor({
  sessionId,
  hostId,
}: {
  sessionId: string;
  hostId?: string;
}) {
  const hosts = useConnectedHosts();
  const connected = !hostId || hosts.includes(hostId);
  const cache = useQueryClient();
  const key = ["task-cost-limit", hostId, sessionId];
  const query = useQuery({
    queryKey: key,
    enabled: connected,
    refetchInterval: () => connected ? taskPollInterval(cache, hostId) : false,
    queryFn: async () => {
      const { data, error } = await clientForSessionHost(hostId).GET(
        "/api/v1/sessions/{sessionId}/cost-limit",
        { params: { path: { sessionId } } },
      );
      if (error) throw apiErrorException(error);
      if (!data || !Number.isFinite(data.reportedCostUsd))
        throw new Error("Task cost limit unavailable");
      return data;
    },
  });
  const [draft, setDraft] = useState<number | null | undefined>();
  const [valid, setValid] = useState(true);
  const save = useMutation({
    mutationFn: async () => {
      const { data, error } = await clientForSessionHost(hostId).PUT(
        "/api/v1/sessions/{sessionId}/cost-limit",
        {
          params: { path: { sessionId: query.data?.taskId ?? sessionId } },
          body: { maxCostUsd: draft ?? null },
        },
      );
      if (error) throw apiErrorException(error);
      return data!;
    },
    onSuccess: (data) => {
      cache.setQueryData(key, data);
      setDraft(undefined);
      void cache.invalidateQueries({ queryKey: workspaceQueryKeyForHost(hostId) });
      void cache.invalidateQueries({ queryKey: ["task-agents", hostId ?? "local", data.taskId] });
    },
  });
  if (!query.data)
    return (
      <p className="text-xs text-muted-foreground">
        {query.isError ? "Task cost limit unavailable" : "Loading task cost limit…"}
      </p>
    );
  const budget = query.data;
  return (
    <InspectorSection surface={false} title="Maximum task cost (USD)">
      <div className="space-y-3">
        <TaskCostLimitField
          hideLabel
          value={draft === undefined ? budget.maxCostUsd : draft}
          onChange={setDraft}
          onValidityChange={setValid}
          disabled={!connected || save.isPending || budget.stopPending}
        />
        <p className="text-xs text-muted-foreground">
          {`\$${budget.reportedCostUsd.toFixed(2)} reported · lead, task agents and every review round. Token-only usage does not count.`}
        </p>
        {(budget.groupReached || budget.groupResumeRequired) && (
          <p role="alert" className="text-sm text-error">
            {budget.groupReached ? "Group limit reached. Raise or remove it in Group spend." : "In Group spend, allow resumption. Then resume stopped agents individually."}
          </p>
        )}
        {budget.reached ? (
          <p role="alert" className="text-sm text-error">
            {budget.stopPending ? "Cost limit reached. Stopping all task agents and reviewers…" : "Cost limit reached. Raise or remove the limit, save, then resume the task."}
          </p>
        ) : null}
        <Button
          size="sm"
          variant="secondary"
          disabled={
            !connected ||
            !valid ||
            draft === undefined ||
            save.isPending ||
            budget.stopPending
          }
          onClick={() => save.mutate()}
        >
          Save cost limit
        </Button>
        {save.error ? (
          <p role="alert" className="text-xs text-error">
            {save.error.message}
          </p>
        ) : null}
      </div>
    </InspectorSection>
  );
}

export function TaskCostLimitSummary({
  value,
}: {
  value: number | null | undefined;
}) {
  return (
    <>
      <span>Max cost</span>
      <span className="tabular-nums">
        {value == null
          ? "Unlimited"
          : new Intl.NumberFormat("en", {
              style: "currency",
              currency: "USD",
              currencyDisplay: "narrowSymbol",
              maximumFractionDigits: 0,
            }).format(value)}
      </span>
    </>
  );
}

/** Uses the same host-qualified cache as inspector edits. */
export function TaskCostLimitBadge({
  sessionId,
  hostId,
}: {
  sessionId: string;
  hostId: string;
}) {
  const hosts = useConnectedHosts();
  const cache = useQueryClient();
  const query = useQuery({
    queryKey: ["task-cost-limit", hostId, sessionId],
    enabled: hosts.includes(hostId),
    refetchInterval: () => taskPollInterval(cache, hostId, 15_000),
    queryFn: async () => {
      const { data, error } = await clientForSessionHost(hostId).GET(
        "/api/v1/sessions/{sessionId}/cost-limit",
        { params: { path: { sessionId } } },
      );
      if (error || !data) throw apiErrorException(error);
      return data;
    },
  });
  return (
    <div
      className="flex items-center justify-between gap-3 border-t border-border/60 px-3.5 py-2 text-[11px] leading-4 text-muted-foreground"
      title="Maximum task cost (USD)"
    >
      {query.data ? (
        <TaskCostLimitSummary value={query.data.maxCostUsd} />
      ) : (
        <span>
          {query.isError ? "Task cost limit unavailable" : "Loading task cost limit…"}
        </span>
      )}
    </div>
  );
}

export function HarnessCostSetting({
  harness,
  hostId,
}: {
  harness: string;
  hostId?: string;
}) {
  const hosts = useConnectedHosts();
  const connected = !hostId || hosts.includes(hostId);
  const cache = useQueryClient();
  const key = ["harness-cost-settings", hostId];
  const query = useQuery({
    queryKey: key,
    enabled: connected,
    queryFn: async () => {
      const { data, error } = await clientForSessionHost(hostId).GET(
        "/api/v1/settings/harness-costs",
      );
      if (error) throw apiErrorException(error);
      return data!;
    },
  });
  const save = useMutation({
    mutationFn: async (countsTowardsLimit: boolean) => {
      const { data, error } = await clientForSessionHost(hostId).PUT(
        "/api/v1/settings/harness-costs",
        { body: { harness, countsTowardsLimit } },
      );
      if (error) throw apiErrorException(error);
      return data!;
    },
    onSuccess: (data) => {
      cache.setQueryData(key, data);
      void cache.invalidateQueries({ queryKey: ["task-group-costs", hostId] });
    },
  });
  const counts =
    query.data?.harnesses?.find((item) => item.harness === harness)
      ?.countsTowardsLimit ?? true;
  return (
    <div className="space-y-2">
      <label className="flex items-center gap-2 text-sm">
        <input
          type="checkbox"
          checked={counts}
          disabled={!connected || !query.data || save.isPending}
          onChange={(event) => save.mutate(event.target.checked)}
        />
        Count reported costs towards task limits
      </label>
      <p className="text-xs text-muted-foreground">
        Applies to this harness on this host, including leads, reviewers and task agents.
      </p>
      {query.error || save.error ? (
        <p role="alert" className="text-xs text-error">
          {(save.error ?? query.error)?.message}
        </p>
      ) : null}
    </div>
  );
}
