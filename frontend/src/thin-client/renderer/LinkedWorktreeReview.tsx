import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { clientForSessionHost } from "../../renderer/lib/host-clients";
import { apiErrorException } from "../../renderer/lib/api-error-exception";
import { useFileAnnotation } from "../../renderer/hooks/useFileAnnotation";
import { FileContentPane } from "../../renderer/components/FileContentPane";
import { Button } from "../../renderer/components/ui/button";

/** A linked checkout is a read-only inspection target, never a session move. */
export function LinkedWorktreeReview({ sessionId, hostId, path, onBack }: {
	sessionId: string;
	hostId?: string;
	path: string;
	onBack: () => void;
}) {
	const [selected, setSelected] = useState(path);
	useEffect(() => setSelected(path), [path]);
	const query = useQuery({
		queryKey: ["linked-worktree", hostId, sessionId, path],
		queryFn: async () => {
			const { data, error } = await clientForSessionHost(hostId).GET("/api/v1/sessions/{sessionId}/workspace/linked-worktree", {
				params: { path: { sessionId }, query: { path } },
			});
			if (error || !data) throw apiErrorException(error, "Could not load this linked worktree.");
			return data;
		},
		staleTime: 3_000,
		refetchInterval: 10_000,
		retry: false,
	});
	const annotation = useFileAnnotation(sessionId, { hostId, source: `Worktree ${query.data?.branch || "detached HEAD"}` });
	return <div className="flex h-full min-h-0 flex-col" data-linked-worktree-review="">
		<div className="flex shrink-0 items-center gap-2 border-b border-border px-3 py-2 text-xs">
			<span className="min-w-0 flex-1 truncate font-medium">Worktree · {query.data?.branch || "detached HEAD"}</span>
			<span className="text-muted-foreground">Read only</span>
			<Button size="xs" variant="quiet" onClick={onBack}>Session checkout</Button>
		</div>
		{query.error ? <div role="alert" className="p-3 text-sm text-destructive">
			{query.error.message} <Button size="xs" variant="quiet" onClick={() => void query.refetch()}>Retry</Button>
		</div> : query.data ? <>
			<div className="max-h-48 shrink-0 overflow-auto border-b border-border p-1.5" aria-label="Worktree changes">
				{query.data.manifest.truncated ? <p className="px-2 py-1 text-xs text-muted-foreground">Some changed files are omitted.</p> : null}
				{query.data.manifest.files.length ? query.data.manifest.files.map(file => <button key={file.path}
					className="flex w-full items-center gap-2 rounded px-2 py-1 text-left text-xs hover:bg-interactive-hover aria-pressed:bg-interactive-hover"
					aria-pressed={selected === file.path} title={file.path} onClick={() => setSelected(file.path)}>
					<span className="min-w-0 flex-1 truncate">{file.path.split(/[\\/]/).pop()}</span>
					<span className="tabular-nums text-success">+{file.additions}</span><span className="tabular-nums text-destructive">−{file.deletions}</span>
				</button>) : <p className="px-2 py-1 text-xs text-muted-foreground">No changes in this worktree.</p>}
			</div>
			<div className="min-h-0 flex-1 overflow-auto">
				<FileContentPane key={`${sessionId}:${selected}`} annotation={annotation} hostId={hostId} sessionId={sessionId}
					path={selected} source={{ kind: "workspace", linkedWorktree: true }} split={false} initialMode="diff" />
			</div>
		</> : <p role="status" className="p-3 text-sm text-muted-foreground">Loading worktree…</p>}
	</div>;
}
