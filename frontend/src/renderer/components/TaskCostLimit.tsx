import { useTranslation } from "react-i18next";
import { useConnectedHosts } from "../hooks/useHostConnection";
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
}: {
  value: number | null | undefined;
  onChange: (value: number | null) => void;
  onValidityChange?: (valid: boolean) => void;
  disabled?: boolean;
  compact?: boolean;
}) {
  const { t } = useTranslation();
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
      <label htmlFor={id} className={compact ? "sr-only" : "font-medium"}>
        {t("taskCost.label")}
      </label>
      <div
        className={
          compact
            ? "flex h-7 items-center gap-1 px-2"
            : "flex items-center gap-3"
        }
      >
        {compact ? (
          <span aria-hidden="true" className="whitespace-nowrap">
            {t("taskCost.compactLabel")}
          </span>
        ) : (
          <span aria-hidden="true">$</span>
        )}
        <Input
          id={id}
          className={
            compact
              ? "h-7 w-20 rounded-lg bg-transparent px-2 text-xs hover:bg-muted/50 focus:bg-input/50 disabled:opacity-100"
              : undefined
          }
          inputMode="numeric"
          value={text}
          disabled={disabled || unlimited}
          aria-invalid={!valid}
          placeholder={t(
            compact ? "taskCost.compactPlaceholder" : "taskCost.placeholder",
          )}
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
          {t("taskCost.unlimited")}
        </label>
      </div>
      {!valid ? (
        <p role="alert" className="text-xs text-error">
          {t("taskCost.invalid")}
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
  const { t } = useTranslation();
  const hosts = useConnectedHosts();
  const connected = !hostId || hosts.includes(hostId);
  const cache = useQueryClient();
  const key = ["task-cost-limit", hostId, sessionId];
  const query = useQuery({
    queryKey: key,
    enabled: connected,
    refetchInterval: connected ? 2000 : false,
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
    },
  });
  if (!query.data)
    return (
      <p className="text-xs text-muted-foreground">
        {t(query.isError ? "taskCost.unavailable" : "taskCost.loading")}
      </p>
    );
  const budget = query.data;
  return (
    <div className="space-y-3 rounded-lg border border-border p-3">
      <TaskCostLimitField
        value={draft === undefined ? budget.maxCostUsd : draft}
        onChange={setDraft}
        onValidityChange={setValid}
        disabled={!connected || save.isPending || budget.stopPending}
      />
      <p className="text-xs text-muted-foreground">
        {t("taskCost.spend", { amount: budget.reportedCostUsd.toFixed(2) })}
      </p>
      {budget.reached ? (
        <p role="alert" className="text-sm text-error">
          {t(budget.stopPending ? "taskCost.stopping" : "taskCost.reached")}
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
        {t("taskCost.save")}
      </Button>
      {save.error ? (
        <p role="alert" className="text-xs text-error">
          {save.error.message}
        </p>
      ) : null}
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
  const { t } = useTranslation();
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
        {t("taskCost.countHarness")}
      </label>
      <p className="text-xs text-muted-foreground">
        {t("taskCost.harnessHint")}
      </p>
      {query.error || save.error ? (
        <p role="alert" className="text-xs text-error">
          {(save.error ?? query.error)?.message}
        </p>
      ) : null}
    </div>
  );
}
