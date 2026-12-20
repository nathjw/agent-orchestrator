import type { ReactNode } from "react";

// The center owns the prominent actions while the header keeps quiet copies.
export function ProjectBoardEmpty({ actions, offer }: { actions: ReactNode; offer?: ReactNode }) {
	return (
		<div className="flex h-full min-h-0 items-center justify-center overflow-y-auto" data-testid="project-board-empty">
			<div className="flex w-full max-w-xl flex-col items-center px-4 pb-empty-offset-y text-center">
				<div className="flex w-full max-w-preview-content flex-col items-center">
					<h2 className="text-subtitle font-semibold tracking-tight text-foreground">No worker sessions yet</h2>
					<p className="mt-2 text-md-sm leading-relaxed text-muted-foreground">Describe a task and the orchestrator plans it, spawns worker sessions, and tracks them here as work moves forward.</p>
					{actions}
				</div>
				{offer}
			</div>
		</div>
	);
}
