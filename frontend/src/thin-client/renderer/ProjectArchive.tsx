import { ConfirmDialog } from "../../renderer/components/ConfirmDialog";
import type { WorkspaceSummary } from "../../renderer/types/workspace";

export function ProjectArchive({ workspace, hostLabel, onClose, onConfirm }: {
	workspace: WorkspaceSummary;
	hostLabel: string;
	onClose: () => void;
	onConfirm: () => void;
}) {
	const kind = workspace.kind === "workspace" ? "workspace" : "project";
	const running = workspace.sessions.filter((session) => !session.isTerminated).length;
	return <ConfirmDialog
		open
		title={`Archive ${kind}`}
		confirmLabel={`Archive ${kind}`}
		destructive
		description={<>
			<p>Archive <strong>{workspace.name}</strong> on <strong>{hostLabel}</strong>?</p>
			<p className="mt-2">This removes it from Agent Orchestrator and stops its sessions. Original repositories and session history are kept. Dirty worktrees are protected.</p>
			{running > 0 && <p className="mt-2 font-medium text-error">{running} active {running === 1 ? "session will" : "sessions will"} be stopped.</p>}
		</>}
		onOpenChange={(open) => { if (!open) onClose(); }}
		onConfirm={() => { onConfirm(); onClose(); }}
	/>;
}
