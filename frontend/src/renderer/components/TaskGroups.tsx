import { type QueryClient, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { components } from "../../api/schema";
import { clientForSessionHost } from "../lib/host-clients";
import { workspaceQueryKeyForHost } from "../hooks/useWorkspaceQuery";
import { isOrchestratorSession, STANDALONE_WORKSPACE_ID, type WorkspaceSession } from "../types/workspace";
import { Pencil, Plus, Trash2 } from "@/components/app-icons";
import { Button } from "./ui/button";
import { TaskGroupSpend } from "./TaskGroupSpend";
import { Input } from "./ui/input";

export type Group = components["schemas"]["TaskGroup"];
export type GroupRef = components["schemas"]["TaskGroupRef"];
export type GroupLaunch = components["schemas"]["TaskGroupLaunch"];
type Scope = { hostId: string; projectId: string };
export type RelatedTask = Scope & { draftId: string } & (
  | { sourceId: string; sourceRevision: number; group?: GroupRef }
  | { sourceId?: never; sourceRevision?: never; group: GroupRef }
);

export function canGroup(session?: WorkspaceSession) {
  return Boolean(
    session?.hostId &&
    session.workspaceId &&
    session.workspaceId !== STANDALONE_WORKSPACE_ID &&
    !session.taskParentId &&
    !isOrchestratorSession(session),
  );
}

const collection = "/api/v1/projects/{projectId}/task-groups";
const member = "/api/v1/projects/{projectId}/task-groups/{groupId}";
const groupsKey = (hostId: string, projectId: string) => ["task-groups", hostId, projectId];

export async function loadTaskGroups(hostId: string, projectId: string) {
  const { data, error, response } = await clientForSessionHost(hostId).GET(collection, {
    params: { path: { projectId } },
  });
  if (response?.status === 404 || response?.status === 501) return null;
  if (error || !Array.isArray(data?.groups)) throw new Error(error?.message);
  return data.groups.filter((group) => group.projectId === projectId);
}

export function taskGroupsQuery(hostId: string, projectId: string, enabled = true) {
  return {
    queryKey: groupsKey(hostId, projectId),
    enabled: enabled && !!hostId && !!projectId && projectId !== STANDALONE_WORKSPACE_ID,
    retry: false,
    queryFn: () => loadTaskGroups(hostId, projectId),
  };
}

export function useTaskGroups(hostId: string, projectId: string, enabled = true) {
  return useQuery(taskGroupsQuery(hostId, projectId, enabled));
}

export function groupRef({ id, revision }: Group): GroupRef {
  return { id, revision };
}

// A conflict can reflect either a renamed group or an intervening edit on the
// source. Refresh both before offering a new choice, without touching the draft.
export async function refreshGroupSelection(
  cache: QueryClient,
  { hostId, projectId }: Scope,
  source?: RelatedTask,
) {
  const groups = await cache.fetchQuery({
    queryKey: groupsKey(hostId, projectId),
    queryFn: () => loadTaskGroups(hostId, projectId),
    staleTime: 0,
    retry: false,
  });
  if (!groups || !source?.sourceId) return;
  const { data, response } = await clientForSessionHost(hostId).GET("/api/v1/sessions/{sessionId}", {
    params: { path: { sessionId: source.sourceId } },
  });
  // Only a definitive absence lets the user remove the source from this launch.
  // A failed refresh leaves the original selection intact.
  if (response?.status === 404) return null;
  const current = data?.session;
  if (current?.id !== source.sourceId || current.projectId !== projectId || current.taskParentId) return;
  const assigned = groups.find((entry) => entry.id === current.taskGroupId);
  if (current.taskGroupId && !assigned) return;
  return { ...source, sourceRevision: current.taskGroupRevision ?? 0, group: assigned && groupRef(assigned) };
}

type PickerProps = Scope & {
  savedId?: string;
  value?: GroupRef;
  disabled?: boolean;
  onChange: (group: GroupRef) => void | Promise<void>;
  onEditing?: (busy: boolean) => void;
  existingTask?: string;
  includeTask?: string;
  needsConfirmation?: boolean;
  onContinueWithoutSource?: () => void;
  className?: string;
};

type Edit = { kind: "new"; requestId: string } | { kind: "rename" | "delete"; target: Group };

export function TaskGroupPicker(props: PickerProps) {
  return <ScopedPicker key={JSON.stringify([props.hostId, props.projectId])} {...props} />;
}

function ScopedPicker({
  hostId,
  projectId,
  savedId,
  value,
  disabled,
  onChange,
  onEditing,
  existingTask,
  includeTask,
  needsConfirmation,
  onContinueWithoutSource,
  className,
}: PickerProps) {
  const { t } = useTranslation();
  const cache = useQueryClient();
  const query = useTaskGroups(hostId, projectId);
  const groups = query.data;
  const id = value?.id ?? savedId ?? "";
  const selected = groups?.find((group) => group.id === id);
  const [edit, setEdit] = useState<Edit>();
  const [name, setName] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [pending, setPending] = useState<GroupRef>();
  const select = async (next: GroupRef) => {
    if (existingTask && next.id && next.id !== savedId) setPending(next);
    else await onChange(next);
  };
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  useEffect(() => {
    onEditing?.(!!edit || busy);
  }, [onEditing, edit, busy]);
  const changed = needsConfirmation || Boolean(id && groups && (!selected || (value && value.revision !== selected.revision)));
  const refresh = () => cache.invalidateQueries({ queryKey: groupsKey(hostId, projectId) });
  const start = (next?: Edit) => {
    setName(next?.kind === "rename" ? next.target.name : "");
    setError("");
    setEdit(next);
  };
  const run = async (action: () => Promise<void>) => {
    if (busy || disabled) return;
    setBusy(true);
    setError("");
    try {
      await action();
      start();
    } catch (cause) {
      setError(cause instanceof Error && cause.message ? cause.message : t("taskGroup.failed"));
      void refresh();
    } finally {
      setBusy(false);
    }
  };
  const apply = () =>
    run(async () => {
      if (!edit) return;
      const client = clientForSessionHost(hostId);
      if (edit.kind === "delete") {
        const result = await client.DELETE(member, {
          params: { path: { projectId, groupId: edit.target.id }, query: { revision: edit.target.revision } },
        });
        if (result.error) throw new Error(t(result.response.status === 409 ? "taskGroup.inUse" : "taskGroup.failed"));
        await refresh();
        if (mounted.current && value?.id === edit.target.id) await onChange({ id: "", revision: 0 });
        return;
      }
      const result =
        edit.kind === "new"
          ? await client.POST(collection, {
              params: { path: { projectId } },
              body: { name: name.trim(), clientRequestId: edit.requestId },
            })
          : await client.PUT(member, {
              params: { path: { projectId, groupId: edit.target.id } },
              body: { name: name.trim(), revision: edit.target.revision },
            });
      if (result.error || !result.data)
        throw new Error(t(result.response?.status === 400 ? "taskGroup.invalid" : "taskGroup.failed"));
      await refresh();
      if (!mounted.current) return;
      if (edit.kind === "new" || value?.id === result.data.id) await select(groupRef(result.data));
    });
  if (!groups && !edit && !id && !includeTask) {
    if (query.isError)
      return (
        <button type="button" className="text-xs text-muted-foreground" onClick={() => void refresh()}>
          {t("taskGroup.retry")}
        </button>
      );
    return null;
  }
  const blocked = busy || disabled || !!onContinueWithoutSource;
  return (
    <div className={["min-w-0 space-y-1 text-xs", className].join(" ")}>
      <div className="flex flex-wrap items-center gap-1">
        {edit ? (
          <>
            {edit.kind === "delete" ? (
              <span>{t("taskGroup.confirmDelete", { name: edit.target.name })}</span>
            ) : (
              <Input
                autoFocus
                aria-label={t("taskGroup.name")}
                maxLength={120}
                className="h-7 w-40 min-w-0 flex-1 text-xs"
                value={name}
                disabled={blocked}
                onChange={(e) => setName(e.target.value)}
                onKeyDown={(e) => {
                  if (e.nativeEvent.isComposing) return;
                  if (e.key === "Escape" || e.key === "Enter") {
                    e.preventDefault();
                    e.stopPropagation();
                    if (e.key === "Escape") start();
                    else if (name.trim()) void apply();
                  }
                }}
              />
            )}
            <Button
              type="button"
              size="sm"
              disabled={blocked || (edit.kind !== "delete" && !name.trim())}
              onClick={apply}
            >
              {t(
                edit.kind === "delete"
                  ? "deleteSession.confirm"
                  : edit.kind === "new"
                    ? "taskGroup.create"
                    : "taskGroup.rename",
              )}
            </Button>
            <Button type="button" size="sm" variant="quiet" disabled={blocked} onClick={() => start()}>
              {t("confirm.cancel")}
            </Button>
          </>
        ) : (
          <>
            <label className="flex min-w-0 flex-1 items-center gap-2 text-muted-foreground">
              {t("taskGroup.label")}
              <select
                className="h-7 max-w-44 min-w-0 rounded-md border border-border bg-background px-1.5 text-foreground"
                disabled={blocked || !groups}
                value={id}
                onChange={(event) => {
                  const next = groups?.find((g) => g.id === event.target.value);
                  if (event.target.value && !next) {
                    setError(t("taskGroup.changed"));
                    return;
                  }
                  void run(async () => select(next ? groupRef(next) : { id: "", revision: 0 }));
                }}
              >
                <option value="" disabled={!!includeTask}>
                  {t(includeTask ? "taskGroup.label" : "taskGroup.none")}
                </option>
                {id && !selected && (
                  <option value={id} disabled>
                    {id}
                  </option>
                )}
                {groups?.map((group) => (
                  <option key={group.id} value={group.id}>
                    {group.name}
                  </option>
                ))}
              </select>
            </label>
            <Button
              type="button"
              size="sm"
              variant="quiet"
              aria-label={t("taskGroup.create")}
              title={t("taskGroup.create")}
              disabled={blocked || !groups}
              onClick={() => start({ kind: "new", requestId: crypto.randomUUID() })}
            >
              <Plus aria-hidden />
            </Button>
            {selected && (
              <>
                <Button
                  type="button"
                  size="sm"
                  variant="quiet"
                  aria-label={t("taskGroup.rename")}
                  title={t("taskGroup.rename")}
                  disabled={blocked}
                  onClick={() => start({ kind: "rename", target: selected })}
                >
                  <Pencil aria-hidden />
                </Button>
                <Button
                  type="button"
                  size="sm"
                  variant="quiet"
                  aria-label={t("taskGroup.delete")}
                  title={t("taskGroup.delete")}
                  disabled={blocked}
                  onClick={() => start({ kind: "delete", target: selected })}
                >
                  <Trash2 aria-hidden />
                </Button>
              </>
            )}
          </>
        )}
      </div>
      {existingTask && pending && <div className="space-y-1">
        <p>{groups?.find(g => g.id === pending.id)?.name}</p>
        <GroupPreview hostId={hostId} projectId={projectId} groupId={pending.id} sessionId={existingTask}
          confirm={() => void run(async () => { await onChange(pending); setPending(undefined); })} />
        <Button type="button" size="sm" variant="ghost" onClick={() => setPending(undefined)}>{t("confirm.cancel")}</Button>
      </div>}
      {includeTask && selected && !onContinueWithoutSource && (
        <GroupPreview hostId={hostId} projectId={projectId} groupId={selected.id} sessionId={includeTask} />
      )}
      {existingTask && selected && <TaskGroupSpend hostId={hostId} group={selected} />}
      {(existingTask || (includeTask && !onContinueWithoutSource)) && (
        <p className="text-muted-foreground">{t("taskGroup.transfer")}</p>
      )}
      {includeTask && (onContinueWithoutSource ? (
        <button type="button" disabled={disabled || busy} className="text-primary underline" onClick={onContinueWithoutSource}>
          {t("taskGroup.continueWithout", { id: includeTask })}
        </button>
      ) : (
        <p className="text-muted-foreground">{t("taskGroup.include", { id: includeTask })}</p>
      ))}
      {changed && !edit && !onContinueWithoutSource && (
        <p role="alert" className={needsConfirmation && selected ? "text-primary" : "text-destructive"}>
          {(!needsConfirmation || !selected) && t("taskGroup.changed")}{" "}
          {selected && (
            <button
              type="button"
              disabled={blocked}
              className="underline"
              onClick={() => void run(async () => onChange(groupRef(selected)))}
            >
              {t("taskGroup.accept")}
            </button>
          )}
        </p>
      )}
      {!groups && !query.isPending && (
        <button type="button" className="underline" onClick={() => void refresh()}>
          {t("taskGroup.retry")}
        </button>
      )}
      {error && (
        <p role="alert" className="text-destructive">
          {error}
        </p>
      )}
    </div>
  );
}

function GroupPreview({ hostId, projectId, sessionId, groupId, confirm }: Scope & {
  sessionId: string;
  groupId: string;
  confirm?: () => void;
}) {
  const { t, i18n } = useTranslation();
  const preview = useQuery({
    queryKey: ["task-group-costs", hostId, projectId, "preview", groupId, sessionId],
    retry: false,
    queryFn: async ({ signal }) => {
      const { data, error } = await clientForSessionHost(hostId).GET(
        "/api/v1/projects/{projectId}/task-groups/{groupId}/preview/{sessionId}",
        { params: { path: { projectId, groupId, sessionId } }, signal },
      );
      if (error || !data || !Number.isFinite(data.projectedUsd)) throw new Error(t("taskGroup.costFailed"));
      return data;
    },
  });
  const usd = new Intl.NumberFormat(i18n.language, { style: "currency", currency: "USD" });
  if (preview.isError) return <p role="alert">{t("taskGroup.costFailed")}</p>;
  if (!preview.data) return <p>{t("common.loading")}</p>;
  return <div className="space-y-1">
    <p>{t("taskGroup.preview", { amount: usd.format(preview.data.taskUsd), total: usd.format(preview.data.projectedUsd) })}</p>
    {preview.data.wouldHold && <p className="text-error" role="alert">{t("taskGroup.warning")}</p>}
    {confirm && <Button type="button" size="sm" variant="secondary" onClick={confirm}>{t("confirm.confirm")}</Button>}
  </div>;
}

export function TaskGroupEditor({ session }: { session: WorkspaceSession }) {
  const cache = useQueryClient();
  const { t } = useTranslation();
  const { hostId, workspaceId: projectId, id: sessionId } = session;
  if (!hostId || !canGroup(session)) return null;
  return (
    <TaskGroupPicker
      className="px-3 py-2"
      key={JSON.stringify([hostId, projectId, sessionId, session.taskGroupRevision])}
      hostId={hostId}
      projectId={projectId}
      existingTask={sessionId}
      savedId={session.taskGroupId}
      onChange={async (group) => {
        const result = await clientForSessionHost(hostId).PUT("/api/v1/projects/{projectId}/tasks/{sessionId}/group", {
          params: { path: { projectId, sessionId } },
          body: { group, revision: session.taskGroupRevision ?? 0 },
        });
        await Promise.all([
          cache.invalidateQueries({ queryKey: workspaceQueryKeyForHost(hostId) }),
          cache.invalidateQueries({ queryKey: ["task-group-costs", hostId, projectId] }),
        ]);
        if (result.error) throw new Error(t(result.error.code === "TASK_GROUP_BUDGET" ? "taskGroup.protected" : "taskGroup.failed"));
      }}
    />
  );
}
