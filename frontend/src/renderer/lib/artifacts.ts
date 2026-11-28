import type { ArtifactKind, WorkspaceSession } from "../types/workspace";
import type { ArtifactBundle } from "../../../../packages/shared/artifacts/deliverables";
import { CloudCpError } from "./cloud-cp/errors";

/** One artifact file in the Artifacts list, with the session that wrote it. */
export type ArtifactRow = {
	/** The artifact's identity, kept when its file is renamed. */
	id?: string;
	path: string;
	name: string;
	kind: ArtifactKind;
	previewUrl?: string;
	inlineUrl?: string;
	rawUrl?: string;
	updatedAt: string;
	sessionId: string;
	sessionTitle: string;
	cloud?: WorkspaceSession["cloud"];
	/** The remote host the session runs on; undefined for this computer's own and Cloud sessions. */
	hostId?: string;
	/** Undefined for a Scratchpad session. */
	projectId?: string;
	/** Set on a row that stands for a bundle directory; `path` is a file inside it. */
	bundle?: ArtifactBundle;
	/** A cloud file's committed version (SHA-256), from its session's artifact list. */
	sha256?: string;

};

/**
 * Whether this person may change or take a copy of a session's artifact files:
 * edit, restore a version, delete, download, copy their contents or copy them
 * to this machine. A local session's files are always theirs. A cloud
 * session's belong to the person who started it, and every other member of
 * the organization only views them; the control plane refuses their edits,
 * restores and deletes. A control plane too old to name the creator leaves
 * the decision to the server. `cloudUserId` is the control-plane ID
 * (useCloudMeUserId), not the desktop's account ID, and undefined until known,
 * when the files stay view only.
 */
export function canChangeSessionArtifacts(cloud: WorkspaceSession["cloud"], cloudUserId: string | undefined): boolean {
	if (!cloud?.createdByUserId) return true;
	return cloud.createdByUserId === cloudUserId;
}

/**
 * What to show when the control plane refused a change to a session's artifact
 * file: its 403 artifact_not_owner reads as `viewOnly`, anything else as is.
 * canChangeSessionArtifacts offers the change on a session with no creator on
 * record, since that looks the same as an older control plane, so this is what
 * a member sees when they try it.
 */
export function artifactChangeError(error: unknown, viewOnly: string): unknown {
	return error instanceof CloudCpError && error.code === "artifact_not_owner" ? new Error(viewOnly) : error;
}

export function artifactKey(artifact: Pick<ArtifactRow, "sessionId" | "path">): string {
	return JSON.stringify([artifact.sessionId, artifact.path]);
}
