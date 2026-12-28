import { isHtmlArtifact } from "../../shared/html-artifact";
import { artifactAtPath } from "../../../../packages/shared/artifacts/deliverables";
import type { SessionArtifact } from "../types/workspace";
import { STANDALONE_WORKSPACE_ID } from "../types/workspace";
import { artifactLink, parseArtifactLink } from "./session-links";
import { fileMediaKind } from "./file-media";
import { isSvgPath } from "./image-files";
import { isStagedAttachmentPath } from "../components/chat/messageAttachments";

export type ReferenceOwner = { hostId: string; sessionId: string; projectId?: string };
export type ResourceReference = ReferenceOwner & (
	| { kind: "artifact"; path: string; artifactId?: string; savedVersion?: number; savedFingerprint?: string }
	| { kind: "attachment"; path: string }
);
export type ResolvedResource = ReferenceOwner & {
	kind: ResourceReference["kind"];
	artifactId?: string;
	path: string;
	displayName: string;
	mediaType: "image" | "video" | "audio" | "pdf" | "html" | "markdown" | "file";
	/** Live references are deliberately not immutable evidence. */
	version: { kind: "live"; currentFingerprint?: string } | { kind: "saved"; number: number; fingerprint?: string; currentFingerprint?: string };
	identity: string;
	/** Navigation to the live document; saved versions are selected by typed input, not a new URL grammar. */
	canonicalHref?: string;
};
export type ReferenceResolution =
	| { status: "loading" }
	| { status: "unavailable"; reason: "invalid" | "disconnected" | "missing" | "unsupported-version" }
	| { status: "error" }
	| { status: "resolved"; resource: ResolvedResource };

export function validArtifactPath(path: string): boolean {
	return path.split("/").every(part => Boolean(part) && part !== "." && part !== ".." && !/[\\\u0000-\u001f\u007f]/.test(part));
}

export function artifactReference(href: string, hostId: string): ResourceReference | undefined {
	const target = parseArtifactLink(href);
	return target && validArtifactPath(target.path) ? { kind: "artifact", hostId, ...target } : undefined;
}

/** Only the existing staged-attachment grammar is eligible, scoped to its owner. */
export function attachmentReference(path: string, owner: ReferenceOwner): ResourceReference | undefined {
	return isStagedAttachmentPath(path) ? { ...owner, kind: "attachment", path } : undefined;
}

export function resolveResourceReference(reference: ResourceReference, files: readonly SessionArtifact[] = []): ReferenceResolution {
	if (!validArtifactPath(reference.path)) return { status: "unavailable", reason: "invalid" };
	const artifact = reference.kind === "artifact"
		? reference.artifactId ? files.find(file => file.id === reference.artifactId) : artifactAtPath(files, reference.path)
		: undefined;
	if (reference.kind === "artifact" && !artifact) return { status: "unavailable", reason: "missing" };
	if (reference.kind === "attachment" && !isStagedAttachmentPath(reference.path)) return { status: "unavailable", reason: "invalid" };
	const savedVersion = reference.kind === "artifact" ? reference.savedVersion : undefined;
	if (savedVersion !== undefined && (!Number.isSafeInteger(savedVersion) || savedVersion < 1)) return { status: "unavailable", reason: "invalid" };
	const path = artifact?.path ?? reference.path;
	if (!validArtifactPath(path)) return { status: "unavailable", reason: "invalid" };
	const version: ResolvedResource["version"] = savedVersion === undefined
		? { kind: "live", currentFingerprint: artifact?.sha256 ?? artifact?.updatedAt }
		: { kind: "saved", number: savedVersion, fingerprint: reference.kind === "artifact" ? reference.savedFingerprint : undefined, currentFingerprint: artifact?.sha256 ?? artifact?.updatedAt };
	return { status: "resolved", resource: {
		hostId: reference.hostId, sessionId: reference.sessionId, projectId: reference.projectId,
		kind: reference.kind, artifactId: artifact?.id, path, displayName: artifact?.name ?? path.split("/").at(-1)!,
		mediaType: artifact && isHtmlArtifact(artifact) ? "html" : isSvgPath(path) ? "image" : fileMediaKind(path) ?? artifact?.kind ?? "file",
		version,
		// A live file and a saved version never deduplicate, even if their bytes match.
		identity: JSON.stringify([reference.hostId, reference.projectId ?? STANDALONE_WORKSPACE_ID, reference.sessionId, reference.kind, artifact?.id ?? path, savedVersion ?? "live"]),
		canonicalHref: artifact ? artifactLink(reference.projectId ?? STANDALONE_WORKSPACE_ID, reference.sessionId, path) : undefined,
	} };
}

/** Carry the verified selection through navigation without encoding versions in live links. */
export function artifactSelection(resource: ResolvedResource) {
	return {
		projectId: resource.projectId, path: resource.path, artifactId: resource.artifactId,
		...(resource.version.kind === "saved" ? { savedVersion: resource.version.number, savedFingerprint: resource.version.fingerprint } : {}),
	};
}
