import { useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { clientForHost } from "../../lib/host-clients";
import type { ConversationActivity, ConversationSnapshot } from "../../types/conversation";
import { activityMemoryWrites } from "./memory-writes";
import { activityMemoryFiles } from "./activity-step";

/** Host configuration only; memory contents are fetched by the expanded row. */
export function useMemoryReads(snapshot: ConversationSnapshot, hostId?: string, sessionId = snapshot.sessionId, useWorkspacePath = true): ConversationSnapshot {
	const { data } = useQuery({
		queryKey: ["session-memory-context", hostId, sessionId],
		enabled: Boolean(hostId && sessionId),
		staleTime: 15_000,
		refetchInterval: 15_000,
		retry: false,
		queryFn: async ({ signal }) => {
			const { data, error } = await clientForHost(hostId!).GET("/api/v1/sessions/{sessionId}/memory-context", {
				params: { path: { sessionId } }, signal,
			});
			if (error) throw error;
			return data;
		},
	});
	// Streaming replies replace the snapshot often. Parse each unchanged tool row
	// once per configuration instead of rescanning retained shell calls per token.
	const annotate = useMemo(() => {
		const cache = new WeakMap<ConversationActivity, ConversationActivity>();
		return (item: ConversationActivity) => {
			if (!data?.directory) return item;
			const cached = cache.get(item);
			if (cached) return cached;
			const workspace = useWorkspacePath ? data.workspacePath : "";
			const writes = activityMemoryWrites(item, data.directory, workspace);
			const paths = activityMemoryFiles(item, data.directory, workspace).filter(path => !writes.some(write => write.path === path));
			const operation = writes.every(write => write.operation === writes[0]?.operation) ? writes[0]?.operation ?? "write" : "write";
			const decorated = paths.length || writes.length ? { ...item,
				...(paths.length && { memoryRead: { paths, sessionId } }),
				...(writes.length && { memoryWrite: { paths: writes.map(write => write.path), sessionId, operation } }),
			} : item;
			cache.set(item, decorated);
			return decorated;
		};
	}, [data?.directory, data?.workspacePath, sessionId, useWorkspacePath]);
	return useMemo(() => {
		if (!hostId || !sessionId || !data?.directory) return snapshot;
		return { ...snapshot, items: snapshot.items.map(item => item.kind === "activity" ? annotate(item) : item) };
	}, [snapshot, annotate, data?.directory, hostId, sessionId]);
}
