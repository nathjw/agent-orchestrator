import { linearEntry, linearSource } from "../../../../packages/product-ui/src/linear-source";
import { workflowEntry, workflowSource } from "../../../../packages/product-ui/src/workflow-source";
import { mergePermission, mergeSource, repositoryScope } from "../../../../packages/product-ui/src/automation-merge";
import { sameTrigger, taskCompletion } from "./automation-events";
import { conversationError, conversationSource, type ConversationProblem } from "../../../../packages/product-ui/src/schedule-conversation";
import { matchesGrantReceipt } from "../../../../packages/product-ui/src/schedule-drafts";
import { checkpointText, type FilePin } from "../../../../packages/product-ui/src/schedule-file";
import { findReceipt, newRun, type Decision } from "../../../../packages/product-ui/src/automation-control";
import { validRepositories } from "../../../../packages/product-ui/src/schedule-workspace";
import { queryOptions, useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { useLayoutEffect } from "react";
import { create } from "zustand";
import type { components } from "../../api/schema";
import { apiErrorCode, apiErrorMessage } from "../../renderer/lib/api-client";
import { clientForHost, connectedHost, connectionRevisionForHost } from "../../renderer/lib/host-clients";
import type { RemoteHost } from "../../renderer/lib/remote-hosts";

export type Automation = components["schemas"]["AutomationResponse"];
export type Run = components["schemas"]["AutomationRunSummaryResponse"];

// Overview can open a list summary before a full history row is available.
export type HistoryRun = Run & Partial<Pick<components["schemas"]["AutomationRunResponse"], "attemptCount" | "claimedAt" | "updatedAt">>;
export type RunDetail = components["schemas"]["AutomationRunDetailResponse"];
export type Version = components["schemas"]["AutomationVersionResponse"];

export class ConversationError extends Error {
	constructor(readonly problem: ConversationProblem) { super(problem.message); }
}
export class UnsupportedRead extends Error {}
export class MissingAutomation extends Error {}

// Rejection from any reader covers all automation queries for this connection,
// including inactive records. A later connection gets a new, increasing revision.
const useRejectedRevision = create<Record<string, number>>(() => ({}));

function reject(host: RemoteHost) {
	const revision = host.revision ?? 0;
	if ((useRejectedRevision.getState()[host.hostId] ?? -1) < revision) {
		useRejectedRevision.setState({ [host.hostId]: revision });
	}
}

export function useAutomationRejected(host?: RemoteHost) {
	const rejected = useRejectedRevision(state => host && state[host.hostId]);
	useLayoutEffect(() => {
		if (host?.failureReason === "unauthorized") reject(host);
	}, [host]);
	return host?.failureReason === "unauthorized" || (rejected !== undefined && (host?.revision ?? 0) <= rejected);
}

function read<T>(host: RemoteHost, result: { data?: T; error?: unknown; response: Response }): T {
	if (result.response.status === 401 || apiErrorCode(result.error) === "DEVICE_REVOKED") {
		reject(host);
		throw new Error("Password rejected");
	}
	// A disconnected host retains its last verified snapshot. An in-flight read
	// must never replace it after the proxy is revoked or swapped.
	if (!currentConnection(host)) {
		throw new Error("Host connection changed.");
	}
	if (result.data) return result.data;
	const code = apiErrorCode(result.error);
	const problem = conversationError(code, apiErrorMessage(result.error, ""));
	if (problem) throw new ConversationError(problem);
	if (code === "AUTOMATION_RUN_NOT_FOUND") throw new MissingAutomation("This run is no longer available.");
	if (code === "AUTOMATION_NOT_FOUND") throw new MissingAutomation("This automation is no longer available.");
	if (code === "NOT_IMPLEMENTED" || [404, 405, 501].includes(result.response.status)) {
		throw new UnsupportedRead("This host does not support the required operation. Reconnect after updating the daemon.");
	}
	throw new Error(apiErrorMessage(result.error, "Could not read automations."));
}

function options(host: RemoteHost) {
	return {
		queryKey: ["automations", host.hostId, host.url, host.revision],
		enabled: host.status === "connected",
		retry: false,
		staleTime: 0,
		refetchInterval: ({ state }: { state: { error: Error | null } }) =>
			state.error instanceof UnsupportedRead || state.error instanceof MissingAutomation ? false as const : 30_000,
	};
}

export function useAutomations(host: RemoteHost, archived = false) {
	const base = options(host);
	return useQuery({
		...base,
		queryKey: archived ? [...base.queryKey, { archived }] : base.queryKey,
		queryFn: async ({ signal }) => {
			const client = clientForHost(host.hostId);
			const items = new Map<string, Automation>();
			const seen = new Set<string>();
			let cursor: string | undefined;
			do {
				const page: components["schemas"]["ListAutomationsResponse"] = read(host, await client.GET("/api/v1/automations", {
					signal, params: { query: { cursor, limit: 100, ...(archived && { archived }) } },
				}));
				for (const item of page.automations) items.set(item.id, item);
				cursor = page.nextCursor;
				if (cursor && seen.has(cursor)) throw new Error("The host repeated an automation cursor.");
				if (cursor) seen.add(cursor);
			} while (cursor);
			return [...items.values()];
		},
	});
}

export function useAutomation(host: RemoteHost, automationId: string, enabled = true) {
	const base = options(host);
	return useQuery({
		...base,
		queryKey: [...base.queryKey, automationId],
		enabled: base.enabled && enabled,
		queryFn: async ({ signal }) => {
			const { automation } = read(host, await clientForHost(host.hostId).GET("/api/v1/automations/{automationId}", {
				signal, params: { path: { automationId } },
			}));
			if (automation.id !== automationId) throw new Error("The host returned a different automation.");
			return automation;
		},
	});
}

export function useCheckpointPreview(host: RemoteHost, automationId: string, generation: number, pin: FilePin) {
	const base = options(host);
	return useQuery({
		...base,
		queryKey: [...base.queryKey, automationId, "checkpoint", generation, pin],
		gcTime: 0,
		refetchInterval: false,
		queryFn: async ({ signal }) => {
			const response = read(host, await clientForHost(host.hostId).GET("/api/v1/automations/{automationId}/checkpoint/{name}", {
				signal, params: { path: { automationId, name: pin.name } },
			}));
			return checkpointText(pin, generation, response) ?? null;
		},
	});
}

export function useAutomationRuns(host: RemoteHost, automationId: string | undefined, limit?: number) {
	const base = options(host);
	return useInfiniteQuery({
		...base,
		queryKey: [...base.queryKey, automationId, "runs", limit],
		initialPageParam: undefined as string | undefined,
		queryFn: async ({ signal, pageParam }) => {
			const client = clientForHost(host.hostId);
			const page = automationId === undefined ? read(host, await client.GET("/api/v1/automations/runs", {
				signal, params: { query: { cursor: pageParam, limit } },
			})) : read(host, await client.GET("/api/v1/automations/{automationId}/runs", {
				signal, params: { path: { automationId }, query: { cursor: pageParam, limit } },
			}));
			if (page.runs.some(run => !run.automationId || !run.id || automationId !== undefined && run.automationId !== automationId)) throw new Error("The host returned unrelated runs.");
			if (page.nextCursor && page.nextCursor === pageParam) throw new Error("The host repeated a run cursor.");
			return page;
		},
		getNextPageParam: (page, _pages, _cursor, cursors) =>
			page.nextCursor && !cursors.includes(page.nextCursor) ? page.nextCursor : undefined,
	});
}

export function useAutomationVersions(host: RemoteHost, automationId: string, enabled = true) {
	const base = options(host);
	return useInfiniteQuery({
		...base, enabled: base.enabled && enabled,
		queryKey: [...base.queryKey, automationId, "versions"],
		initialPageParam: undefined as string | undefined,
		queryFn: async ({ signal, pageParam }) => {
			const page = read(host, await clientForHost(host.hostId).GET("/api/v1/automations/{automationId}/versions", {
				signal, params: { path: { automationId }, query: { cursor: pageParam } },
			}));
			if (page.versions.some(v => v.automationId !== automationId)) throw new Error("The host returned unrelated versions.");
			if (page.nextCursor && page.nextCursor === pageParam) throw new Error("The host repeated a version cursor.");
			return page;
		},
		getNextPageParam: (page, _pages, _cursor, cursors) =>
			page.nextCursor && !cursors.includes(page.nextCursor) ? page.nextCursor : undefined,
	});
}

export function terminal(run: Run) {
	return run.status === "completed" || run.status === "failed" || run.status === "skipped" || run.status === "cancelled";
}

// History summaries omit the assigned turn, including cancellation. Share the
// receipt between the row, Overview and inspector. Only live records need polling.
export function runDetailOptions(host: RemoteHost, item: Pick<Automation, "id" | "projectId" | "target" | "revision">, run: Run) {
	const automationId = item.id;
	const base = options(host);
	return queryOptions({
		...base,
		queryKey: [...base.queryKey, automationId, "run", run.id, run.status, run.stage, run.revision, run.sessionId, run.attemptCount],
		staleTime: terminal(run) ? Infinity : 0,
		refetchInterval: terminal(run) ? false : base.refetchInterval,
		queryFn: async ({ signal }) => {
			const detail = read(host, await clientForHost(host.hostId).GET("/api/v1/automations/{automationId}/runs/{runId}", {
				signal, params: { path: { automationId, runId: run.id } },
			}));
			const { run: record, settings, turn } = detail;
			// Deleting a worker clears the run link, even between the history
			// and detail reads. The assigned turn retains the original owner.
			const unlinked = record && terminal(record) && !record.sessionId;
			const owner = record?.sessionId || run.sessionId;
			const scheduled = item.target === "standalone" || item.target === "worktree";
			const earlierWorkspace = scheduled && settings?.kind === "worker" && settings.revision < item.revision &&
				(settings.target === "standalone" && settings.projectId === "" ||
					settings.target === "worktree" && typeof settings.projectId === "string" && !!settings.projectId);
			const wrongWorkspace = settings && !earlierWorkspace && (settings.projectId !== item.projectId || settings.target !== item.target);
			if (record?.automationId !== automationId || record.id !== run.id || record.scheduledFor !== run.scheduledFor ||
				(record.revision ?? null) !== (run.revision ?? null) || (terminal(run) && record.status !== run.status) ||
				(!unlinked && run.sessionId && run.sessionId !== record.sessionId) ||
				(settings && (settings.automationId !== automationId || wrongWorkspace || !record.revision || settings.revision !== record.revision)) ||
				(turn && (turn.id !== record.id || !turn.sessionId || (!unlinked && !record.sessionId) ||
					(owner && turn.sessionId !== owner)))) {
				throw new Error("The host returned a different run or settings.");
			}
			return detail;
		},
	});
}

export type Capabilities = components["schemas"]["AutomationCapabilitiesResponse"];
export type Preview = components["schemas"]["PreviewAutomationResponse"];
export type PreviewInput = components["schemas"]["PreviewAutomationRequest"];
export type Write =
	| { id?: undefined; body: components["schemas"]["CreateAutomationRequest"] }
	| { id: string; body: components["schemas"]["UpdateAutomationRequest"] };

export function useAutomationCapabilities(host: RemoteHost, projectId?: string) {
	const base = options(host);
	return useQuery({
		...base,
		queryKey: [...base.queryKey, { capabilities: true, projectId }],
		queryFn: async ({ signal }) => read(host, await clientForHost(host.hostId).GET("/api/v1/automations/capabilities", { signal, params: { query: { projectId } } })),
	});
}

export function useAutomationWorkerDefaults(host: RemoteHost, projectId: string, worker: string) {
	const base = options(host);
	return useQuery({
		...base,
		enabled: base.enabled && !!projectId && !!worker,
		queryKey: [...base.queryKey, { projectId, workerDefaults: worker }],
		queryFn: async ({ signal }) => {
			const { defaults } = read(host, await clientForHost(host.hostId).GET("/api/v1/projects/{projectId}/task-launch", {
				signal, params: { path: { projectId }, query: { worker } },
			}));
			if (defaults?.projectId !== projectId || defaults.worker !== worker || !defaults.config ||
				![defaults.config.model, defaults.config.effort].every(v => v === undefined || typeof v === "string"))
				throw new Error("Invalid project worker defaults.");
			// Scheduled workers inherit only these settings, never project permissions.
			return { model: defaults.config.model || "", effort: defaults.config.effort || "" };
		},
	});
}

export function currentConnection(host: RemoteHost) {
	return connectedHost(host.hostId)?.url === host.url && connectionRevisionForHost(host.hostId) === host.revision;
}

export function useConversationSource(host: RemoteHost, item?: Automation, enabled = false) {
	const base = options(host);
	const ref = item?.checkpoint?.conversationInput;
	return useQuery({
		...base,
		queryKey: [...base.queryKey, item?.id, "conversation-source", item?.checkpointGeneration, ref],
		enabled: base.enabled && enabled && !!ref?.runId && item?.checkpoint?.status === "ready",
		staleTime: Infinity, refetchInterval: false,
		queryFn: async ({ signal }) => {
			if (!item || !ref) return null;
			const { run } = read(host, await clientForHost(host.hostId).GET("/api/v1/automations/{automationId}/runs/{runId}", {
				signal, params: { path: { automationId: item.id, runId: ref.runId } },
			}));
			return run?.automationId === item.id && conversationSource(ref, run) ? run : null;
		},
	});
}

export function useAutomationPreview(host: RemoteHost, body?: PreviewInput, source?: Automation) {
	const base = options(host);
	return useQuery({
		...base,
		queryKey: [...base.queryKey, { preview: body, generation: source?.checkpointGeneration, revision: source?.revision, next: source?.nextRunAt }],
		enabled: base.enabled && !!body,
		gcTime: 0,
		queryFn: async ({ signal }) => {
			// A new input immediately leaves the old query, including during debounce.
			await new Promise(resolve => setTimeout(resolve, 250));
			signal.throwIfAborted();
			if (!body || !currentConnection(host)) throw new Error("Host connection changed.");
			const client = clientForHost(host.hostId);
			const preview = async (input: PreviewInput) => read(host, await client.POST("/api/v1/automations/preview", { signal, body: input }));
			let input = body;
			// A combined preset and zone change needs the daemon to move the
			// existing start first. Sending a bare replacement would reset it.
			const start = source?.rrule.match(/^DTSTART[^\n]*\n/)?.[0];
			if (start && body.rrule?.startsWith(start) && body.timezone && body.timezone !== source?.timezone) {
				const moved = await preview({ ...body, rrule: undefined, count: 1 });
				signal.throwIfAborted();
				const prefix = moved.rrule.match(/^DTSTART[^\n]*\n/)?.[0];
				if (!prefix || moved.timezone !== body.timezone) throw new Error("Could not preserve the schedule start in this time zone.");
				input = { ...body, rrule: prefix + body.rrule.slice(start.length) };
			}
			const result = await preview(input);
			if (input.target === "worktree" && !validRepositories(result.repositories)) throw new Error("The host did not verify the project branches.");
			if (!result.rrule || !result.timezone || !result.nextRuns?.length ||
				result.nextRuns.some(value => !Number.isFinite(Date.parse(value)))) throw new Error("Incomplete schedule preview.");
			return result;
		},
	});
}

// Only a definite rejection unlocks the form. On transport errors the daemon
// may already have committed the operation. Recover with the identical receipt key.
export class SaveRejected extends Error {
	constructor(message: string, readonly code?: string, readonly status?: number) { super(message); }
}

export async function saveAutomation(host: RemoteHost, write: Write, base?: Automation) {
	if (!currentConnection(host)) throw new Error("Host connection changed.");
	const client = clientForHost(host.hostId);
	const signal = AbortSignal.timeout(30_000);
	const result = write.id === undefined
		? await client.POST("/api/v1/automations", { body: write.body, signal })
		: await client.PATCH("/api/v1/automations/{automationId}", {
			body: write.body, signal, params: { path: { automationId: write.id } },
		});
	const status = result.response.status;
	if (currentConnection(host) && status >= 400 && status < 500 && status !== 408) {
		if (status === 401 || apiErrorCode(result.error) === "DEVICE_REVOKED") reject(host);
		throw new SaveRejected(apiErrorMessage(result.error, "Could not save automation."), apiErrorCode(result.error), status);
	}
	const { automation } = read(host, result);
	const target = write.body.target ?? base?.target;
	const projectId = target === "standalone" ? "" : write.body.projectId ?? base?.projectId;
	const grant = "revokeDraftGrant" in write.body && write.body.revokeDraftGrant ? undefined : write.body.draftGrant ?? base?.draftGrant;
	if (!automation?.id || write.body.draftGrant?.markPending && !automation.draftGrant?.markPending ||
		!matchesGrantReceipt(automation.draftGrant, grant) || !sameTrigger(automation.trigger, write.body.trigger ?? base?.trigger) || !!automation.continueConversation !== (write.body.continueConversation ?? !!base?.continueConversation) ||
		!!automation.compactAfterSuccess !== (write.body.compactAfterSuccess ?? !!base?.compactAfterSuccess) ||
		write.body.checkpointName != null && (automation.checkpointName || "") !== write.body.checkpointName || automation.target !== target || automation.projectId !== projectId || !(automation.revision > 0) ||
		(write.id !== undefined && automation.id !== write.id)) throw new Error("Invalid automation receipt.");
	return automation;
}

export async function controlAutomation(host: RemoteHost, d: Decision, check: boolean) {
	if (!currentConnection(host)) throw new Error("Host connection changed.");
	const client = clientForHost(host.hostId);
	const signal = AbortSignal.timeout(30_000);
	const { automationId, action, runId, body } = d;
	const path = { automationId };
	if (check) {
		if (newRun(action)) {
			return { run: await findReceipt(d, async cursor => {
				const page = read(host, await client.GET("/api/v1/automations/{automationId}/runs", {
					signal, params: { path, query: { limit: 25, cursor: cursor || undefined } },
				}));
				return { rows: page.runs, cursor: page.nextCursor };
			}) };
		}
		if (!runId) return read(host, await client.GET("/api/v1/automations/{automationId}", { signal, params: { path } }));
		const { run } = read(host, await client.GET("/api/v1/automations/{automationId}/runs/{runId}", {
			signal, params: { path: { automationId, runId } },
		}));
		return { run };
	}
	const result = action === "reset-checkpoint" || action === "archive" || action === "restore" || action === "run-now"
		? await client.POST(`/api/v1/automations/{automationId}/${action}`, { body, signal, params: { path } })
		: await client.POST(`/api/v1/automations/{automationId}/runs/{runId}/${action}`, {
			body, signal, params: { path: { automationId, runId: runId! } },
		});
	const status = result.response.status;
	if (currentConnection(host) && (status === 501 || status >= 400 && status < 500 && status !== 408)) {
		if (status === 401 || apiErrorCode(result.error) === "DEVICE_REVOKED") reject(host);
		throw new SaveRejected(apiErrorMessage(result.error, "Request declined. Review settings and refresh."), apiErrorCode(result.error), status);
	}
	return read(host, result);
}

export function useEventSources(host: RemoteHost, enabled: boolean) {
	const base = options(host);
	return useQuery({
		...base, enabled: base.enabled && enabled,
		queryKey: [...base.queryKey, { taskSources: true }],
		queryFn: async ({ signal }) => {
			const { sources } = read(host, await clientForHost(host.hostId).GET("/api/v1/automations/sources", { signal }));
			if (!Array.isArray(sources)) throw new UnsupportedRead("Event sources unavailable.");
			return sources.filter(({ source, health }) => source?.permission && source.scope && health && Array.isArray(source.fields) &&
				(source.id === taskCompletion || source.id === mergeSource && source.permission === mergePermission && repositoryScope(source.scope) || linearEntry({ source, health }) || workflowEntry({ source, health })));
		},
	});
}

export function useEventPreview(host: RemoteHost, body?: components["schemas"]["PreviewEventsRequest"], revision?: number) {
	const base = options(host);
	return useQuery({
		...base, enabled: base.enabled && !!body?.samples.length,
		queryKey: [...base.queryKey, { eventPreview: body, revision }],
		gcTime: 0, refetchInterval: false,
		queryFn: async ({ signal }) => {
			await new Promise(resolve => setTimeout(resolve, 250));
			signal.throwIfAborted();
			if (!body || !currentConnection(host)) throw new Error("Host connection changed.");
			const { decisions } = read(host, await clientForHost(host.hostId).POST("/api/v1/automations/events/preview", { signal, body }));
			if (decisions?.length !== body.samples.length || decisions.some(d => typeof d.matched !== "boolean" || !d.reason))
				throw new Error("Incomplete event preview.");
			return decisions;
		},
	});
}

export function useEventChecks(host: RemoteHost, automationId: string) {
	const base = options(host);
	return useInfiniteQuery({
		...base,
		queryKey: [...base.queryKey, automationId, "checks"],
		initialPageParam: undefined as string | undefined,
		queryFn: async ({ signal, pageParam }) => {
			const page = read(host, await clientForHost(host.hostId).GET("/api/v1/automations/{automationId}/checks", {
				signal, params: { path: { automationId }, query: { cursor: pageParam, limit: 25 } },
			}));
			if (!Array.isArray(page.checks) || page.checks.some(row => row.event && row.event.id !== row.eventId))
				throw new Error("Invalid event check evidence.");
			if (page.nextCursor && page.nextCursor === pageParam) throw new Error("The host repeated a check cursor.");
			return page;
		},
		getNextPageParam: (page, _pages, _cursor, cursors) =>
			page.nextCursor && !cursors.includes(page.nextCursor) ? page.nextCursor : undefined,
	});
}

// Checks identify an occurrence by ID and revision, without its scheduled
// instant or current status. Resolve that receipt before opening RunRecord.
export async function checkedRun(host: RemoteHost, automationId: string, runId: string, revision: number) {
	if (!currentConnection(host)) throw new Error("Host connection changed.");
	const { run } = read(host, await clientForHost(host.hostId).GET("/api/v1/automations/{automationId}/runs/{runId}", {
		signal: AbortSignal.timeout(30_000), params: { path: { automationId, runId } },
	}));
	if (run?.id !== runId || run.automationId !== automationId || run.source !== "event" || (run.releasedFrom ?? run.revision) !== revision)
		throw new Error("The host returned a different event run.");
	return run;
}

export function useDraftLanes(host: RemoteHost, projectId?: string) {
	const base = options(host);
	return useQuery({
		...base, enabled: base.enabled && !!projectId,
		queryKey: [...base.queryKey, { draftLanes: projectId }],
		queryFn: async ({ signal }) => {
			if (!projectId || !currentConnection(host)) throw new Error("Host connection changed.");
			const queue = read(host, await clientForHost(host.hostId).GET("/api/v1/projects/{projectId}/work-queue", {
				signal, params: { path: { projectId } },
			}));
			if (queue.queue?.projectId !== projectId || !Array.isArray(queue.lanes)) throw new Error("Could not verify destination lanes.");
			return { lanes: queue.lanes, running: queue.queue.running };
		},
	});
}

export function useDraftItem(host: RemoteHost, projectId: string, itemId: string, enabled: boolean) {
	const base = options(host);
	return useQuery({
		...base, enabled: base.enabled && enabled,
		queryKey: [...base.queryKey, { projectId, itemId }],
		queryFn: async ({ signal }) => {
			if (!currentConnection(host)) throw new Error("Host connection changed.");
			const result = await clientForHost(host.hostId).GET("/api/v1/projects/{projectId}/work-queue/items/{itemId}", {
				signal, params: { path: { projectId, itemId } },
			});
			if (currentConnection(host) && result.response.status === 404 && apiErrorCode(result.error) === "WORK_ITEM_NOT_FOUND") return null;
			return read(host, result).item;
		},
	});
}

export async function discoverLinear(host: RemoteHost, body: components["schemas"]["DiscoverLinearRequest"], signal: AbortSignal) {
	if (!currentConnection(host)) throw new Error("Host connection changed.");
	return read(host, await clientForHost(host.hostId).POST("/api/v1/automations/sources/linear", { body, signal }));
}

export async function discoverWorkflows(host: RemoteHost, body: components["schemas"]["DiscoverWorkflowsRequest"], signal: AbortSignal) {
	if (!currentConnection(host)) throw new Error("Host connection changed.");
	return read(host, await clientForHost(host.hostId).POST("/api/v1/automations/sources/workflows", { body, signal }));
}

export async function checkEventSource(host: RemoteHost, scope: string, expectedGaps?: number, linear = false) {
	if (!currentConnection(host)) throw new Error("Host connection changed.");
	const client = clientForHost(host.hostId);
	const signal = AbortSignal.timeout(30_000);
	const body = { source: linear ? linearSource : workflowSource, scope };
	return expectedGaps === undefined
		? read(host, await client.POST("/api/v1/automations/sources/test", { body, signal }))
		: read(host, await client.POST("/api/v1/automations/sources/resync", { body: { ...body, expectedGaps }, signal }));
}
