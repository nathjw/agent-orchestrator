import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import type { components } from "../../api/schema";
import { apiErrorCode, apiErrorMessage } from "../../renderer/lib/api-client";
import { clientForHost, connectedHost, connectionRevisionForHost } from "../../renderer/lib/host-clients";
import type { RemoteHost } from "../../renderer/lib/remote-hosts";

export type Automation = components["schemas"]["AutomationResponse"];
export type Run = components["schemas"]["AutomationRunSummaryResponse"];

export class UnsupportedRead extends Error {}
export class MissingAutomation extends Error {}

function read<T>(host: RemoteHost, result: { data?: T; error?: unknown; response: Response }): T {
	// A disconnected host retains its last verified snapshot. An in-flight read
	// must never replace it after the proxy is revoked or swapped.
	if (connectedHost(host.hostId)?.url !== host.url || connectionRevisionForHost(host.hostId) !== host.revision) {
		throw new Error("Host connection changed.");
	}
	if (result.data) return result.data;
	const code = apiErrorCode(result.error);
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

export function useAutomations(host: RemoteHost) {
	return useQuery({
		...options(host),
		queryFn: async ({ signal }) => {
			const client = clientForHost(host.hostId);
			const items = new Map<string, Automation>();
			const seen = new Set<string>();
			let cursor: string | undefined;
			do {
				const page: components["schemas"]["ListAutomationsResponse"] = read(host, await client.GET("/api/v1/automations", {
					signal, params: { query: { cursor, limit: 100 } },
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

export function useAutomation(host: RemoteHost, automationId: string) {
	const base = options(host);
	return useQuery({
		...base,
		queryKey: [...base.queryKey, automationId],
		queryFn: async ({ signal }) => {
			const { automation } = read(host, await clientForHost(host.hostId).GET("/api/v1/automations/{automationId}", {
				signal, params: { path: { automationId } },
			}));
			if (automation.id !== automationId) throw new Error("The host returned a different automation.");
			return automation;
		},
	});
}

export function useAutomationRuns(host: RemoteHost, automationId: string) {
	const base = options(host);
	return useInfiniteQuery({
		...base,
		queryKey: [...base.queryKey, automationId, "runs"],
		initialPageParam: undefined as string | undefined,
		queryFn: async ({ signal, pageParam }) => {
			const page = read(host, await clientForHost(host.hostId).GET("/api/v1/automations/{automationId}/runs", {
				signal, params: { path: { automationId }, query: { cursor: pageParam } },
			}));
			if (page.runs.some(run => run.automationId !== automationId)) throw new Error("The host returned unrelated runs.");
			if (page.nextCursor && page.nextCursor === pageParam) throw new Error("The host repeated a run cursor.");
			return page;
		},
		getNextPageParam: (page, _pages, _cursor, cursors) =>
			page.nextCursor && !cursors.includes(page.nextCursor) ? page.nextCursor : undefined,
	});
}
