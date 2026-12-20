import { useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { BookOpen, BookOpenCheck, ChevronRight } from "lucide-react";
import { clientForHost } from "../../lib/host-clients";
import { apiErrorMessage } from "../../lib/api-client";
import type { ConversationActivity } from "../../types/conversation";
import { cn } from "../../lib/utils";
import { stripMarkdownFrontmatter } from "../../lib/markdown-frontmatter";
import { Button } from "../ui/button";
import { ChatMarkdown } from "./ChatMarkdown";

export function MemoryReadRow({ activity, hostId, children, write = false }: { activity: ConversationActivity; hostId?: string; children: ReactNode; write?: boolean }) {
	const [open, setOpen] = useState(false);
	const read = (write ? activity.memoryWrite : activity.memoryRead)!;
	const operation = activity.memoryWrite?.operation ?? "write";
	const Icon = write ? BookOpenCheck : BookOpen;
	const state = activity.status === "running" || activity.status === "pending" ? "reading"
		: activity.status === "failed" ? "failed" : activity.status === "cancelled" ? "cancelled"
		: activity.status === "recovered" ? "attempted" : "read";
	const writeState = state === "reading" ? `${operation}Live` as const : state === "read" ? operation
		: state === "failed" ? "writeFailed" : state === "cancelled" ? "writeCancelled" : "writeAttempted";
	return <div data-testid={write ? "memory-write-row" : "memory-read-row"} className="min-w-0 py-1">
		<button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className="flex w-full min-w-0 items-center gap-2 rounded-sm text-left text-xs text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring">
			<Icon aria-hidden="true" className="size-3 shrink-0 text-accent-strong" />
			<span className="shrink-0">{memoryLabels[write ? writeState : state]}</span>{" "}
			<span className="truncate text-foreground" title={read.paths.join("\n")}>{read.paths.map(path => path.split("/").at(-1)).join(", ")}</span>
			<ChevronRight aria-hidden="true" className={cn("size-3 shrink-0 transition-transform", open && "rotate-90")} />
		</button>
		{open && <div className="mt-2 space-y-3 border-l border-border pl-4">
			<p className="text-xs text-muted-foreground">{write ? "Current saved file · may have changed since this call. Detected write requests; status applies to the whole tool call." : "Current saved file · may have changed since this read"}</p>
			{read.paths.map(path => <SavedMemoryFile key={path} hostId={hostId} sessionId={read.sessionId} path={path} refreshKey={write ? `${activity.id}:${activity.status}` : undefined} />)}
			<details className="text-xs text-muted-foreground"><summary className="cursor-pointer">Tool call and output</summary>{children}</details>
		</div>}
	</div>;
}

function SavedMemoryFile({ hostId, sessionId, path, refreshKey }: { hostId?: string; sessionId: string; path: string; refreshKey?: string }) {
	const [raw, setRaw] = useState(false);
	const query = useQuery({
		queryKey: ["memory-file", hostId, sessionId, path, refreshKey],
		enabled: Boolean(hostId),
		retry: false,
		gcTime: 0,
		queryFn: async ({ signal }) => {
			const { data, error } = await clientForHost(hostId!).GET("/api/v1/sessions/{sessionId}/memory-file", {
				params: { path: { sessionId }, query: { path } }, signal,
			});
			if (error) throw error;
			return data;
		},
	});
	return <section aria-label={path} className="min-w-0 space-y-2">
		<div className="flex flex-wrap items-center justify-between gap-2">
			<div className="min-w-0 break-all font-mono text-xs text-muted-foreground">{path}</div>
			{hostId && query.isSuccess && <Button variant="quiet" size="xs" aria-pressed={raw} onClick={() => setRaw(!raw)}>Raw Markdown</Button>}
		</div>
		{!hostId ? <p role="status">Connect to the source host to view this memory.</p>
			: query.isError ? <div role="alert" className="text-xs text-error">{apiErrorMessage(query.error)} <button type="button" className="underline" onClick={() => void query.refetch()}>Retry</button></div>
			: query.isPending ? <p role="status" className="text-xs text-muted-foreground">Loading memory…</p>
			: <div className="max-h-96 overflow-auto break-words rounded-md bg-muted/30 p-3">
				{raw ? <pre className="whitespace-pre-wrap font-mono text-xs text-foreground">{query.data?.content || "Empty memory file"}</pre>
					: <ChatMarkdown text={stripMarkdownFrontmatter(query.data?.content ?? "") || "Empty memory file"} safeOrigin />}
			</div>}
	</section>;
}

const memoryLabels = {
	create: "Created memory",
	createLive: "Creating memory",
	update: "Updated memory",
	updateLive: "Updating memory",
	write: "Wrote memory",
	writeLive: "Writing memory",
	writeFailed: "Memory write failed",
	writeCancelled: "Memory write cancelled",
	writeAttempted: "Memory write attempted",
	read: "Read memory",
	reading: "Reading memory",
	failed: "Memory read failed",
	cancelled: "Memory read cancelled",
	attempted: "Memory read attempted",
};
