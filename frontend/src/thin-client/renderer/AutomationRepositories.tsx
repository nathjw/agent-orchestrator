import { repositoryLabel, validRepositories, type Repository } from "../../../../packages/product-ui/src/schedule-workspace";
import { GitBranch } from "../../renderer/components/app-icons";

export function Repositories({ project, rows, pinned }: { project: string; rows?: Repository[]; pinned?: boolean }) {
	if (!validRepositories(rows)) return null;
	return <section className="min-w-0 select-text space-y-2 text-xs [overflow-wrap:anywhere]">
		<h3 className="font-medium text-foreground">{pinned ? "Pinned base commits" : "Fresh checkouts · Fetched at launch"}</h3>
		{rows.map(r => <div className="flex gap-2" key={r.relativePath}>
			<GitBranch className="size-4 shrink-0" />
			<div className="min-w-0"><strong>{repositoryLabel(r, project)}</strong>
				<p>{r.remote}/{r.branch}</p>{pinned && <code>{r.sha || "Commit unavailable"}</code>}</div>
		</div>)}
		{!pinned && rows.length > 1 && <p>All repositories must be ready before the agent starts.</p>}
	</section>;
}
