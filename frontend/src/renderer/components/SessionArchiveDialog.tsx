import { type ReactElement, useEffect, useId, useState } from "react";
import { sessionArtifacts, type WorkspaceSession } from "../types/workspace";
import { ConfirmDialog } from "./ConfirmDialog";
import { Checkbox } from "./ui/checkbox";

export type SessionArchiveChoice = { deleteArtifacts: boolean };

// Archiving is reversible — the session moves to the board's Archive section and
// can be restored from there — so this reuses the shared confirm modal without
// the destructive red fill rather than the old inline popover, which read like a
// delete prompt. Callers keep driving `open` themselves: the trigger is rendered
// as-is so repeated taps re-open the confirm instead of toggling it shut.
//
// Put a tooltip inside `trigger`, never around this component: a portal stays a
// React child, so the confirm's focus would open the tooltip above it, and the
// tooltip would take Escape.
//
// A session with artifact files also offers an unchecked "Delete N
// artifacts" box. Checking it turns Confirm destructive, since the delete
// cannot be undone and a restored session comes back without the files.
export function SessionArchiveDialog({
	onConfirm,
	onOpenChange,
	open,
	session,
	trigger,
}: {
	onConfirm: (choice: SessionArchiveChoice) => void;
	onOpenChange: (open: boolean) => void;
	open: boolean;
	session?: WorkspaceSession;
	/** Omitted when a shortcut, not a visible control, opens the confirm. */
	trigger?: ReactElement;
}) {
	const checkboxId = useId();
	const [deleteArtifacts, setDeleteArtifacts] = useState(false);
	// Every open starts from keeping the artifacts.
	useEffect(() => {
		if (open) setDeleteArtifacts(false);
	}, [open]);
	const artifactCount = session ? sessionArtifacts(session).length : 0;
	const deleting = artifactCount > 0 && deleteArtifacts;
	return (
		<>
			{trigger}
			<ConfirmDialog
				cancelLabel="No"
				confirmAriaLabel="Confirm, archive session"
				confirmLabel="Confirm"
				description="You can always restore it from the Archive section later."
				destructive={deleting}
				onConfirm={() => onConfirm({ deleteArtifacts: deleting })}
				onOpenChange={onOpenChange}
				open={open}
				title="Are you sure you want to archive this session?"
			>
				{artifactCount > 0 ? (
					<div className="flex items-start gap-2">
						<Checkbox
							id={checkboxId}
							className="mt-0.5"
							checked={deleteArtifacts}
							onCheckedChange={(next) => setDeleteArtifacts(next === true)}
						/>
						<div className="min-w-0 text-control leading-5">
							<label htmlFor={checkboxId} className="text-foreground">
								{artifactCount === 1 ? `Delete ${artifactCount} artifact` : `Delete ${artifactCount} artifacts`}
							</label>
							<p className="text-settings-muted">{artifactCount === 1 ? "This can't be undone, and a restored session starts without it." : "This can't be undone, and a restored session starts without them."}</p>
						</div>
					</div>
				) : null}
			</ConfirmDialog>
		</>
	);
}
