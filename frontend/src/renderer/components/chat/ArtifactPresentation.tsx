import { useTaskResults } from "../TaskResults";
import { resultEntries } from "../../../../../packages/shared/artifacts/results";
import { useUiStore } from "../../stores/ui-store";
import { STANDALONE_WORKSPACE_ID } from "../../types/workspace";
import { connectionRevisionForHost, subscribeConnectedHosts } from "../../lib/host-clients";
import { HtmlFrameRetention } from "../../lib/html-frame-budget";
import { createContext, useContext, useMemo, useLayoutEffect, useState, useSyncExternalStore, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { artifactReference, resolveResourceReference, type ReferenceOwner, type ResourceReference, type ResolvedResource } from "../../lib/artifact-reference";
import { authoredArtifacts, presentationIdentity } from "../../lib/artifact-presentation";
import { referenceOwnerQuery, useReferenceConnection } from "../../lib/use-artifact-reference";
import type { SessionArtifact } from "../../types/workspace";
import type { ConversationItem } from "../../types/conversation";
import { readArtifactRef, readRenderRef, renderResourceOwner } from "../../lib/render-frame";
import { useChatReferenceOwner } from "./chat-image-source";

type Candidate = { placement: string; reference: ResourceReference };
const Presentations = createContext<{ placements: ReadonlyMap<string, string>; pending: ReadonlySet<string>; deferred: ReadonlySet<string> } | undefined>(undefined);
export const ArtifactMessage = createContext("");
export const ArtifactSourceOffset = createContext(0);
const ownerKey = (owner: ReferenceOwner) => JSON.stringify([owner.hostId, owner.projectId ?? STANDALONE_WORKSPACE_ID, owner.sessionId]);

function OwnerMetadata({ owner, receive }: { owner: ReferenceOwner; receive: (key: string, files: SessionArtifact[] | undefined) => void }) {
	const connection = useReferenceConnection(owner.hostId);
	const revision = useSyncExternalStore(subscribeConnectedHosts, () => connectionRevisionForHost(owner.hostId));
	const metadata = useQuery({ ...referenceOwnerQuery(owner, connection, revision), enabled: Boolean(connection), refetchInterval: connection ? 15_000 : false });
	useLayoutEffect(() => { receive(ownerKey(owner), connection && metadata.data ? metadata.data.artifactFiles : undefined); }, [connection, metadata.data, owner, receive]);
	return null;
}

/** Built from the timeline's visible-item priority, independent of child mount/effect order and virtualization. */
export function TurnArtifactPresentations({ items, children, turnKey = "", retain }: { items: ConversationItem[]; children: ReactNode; turnKey?: string; retain?: (turnKey: string, lease: symbol, retained: boolean) => void }) {
	const owner = useChatReferenceOwner();
 const results = useTaskResults();
	const renderMath = useUiStore(state => state.renderMath);
	const retainFrame = useMemo(() => (lease: symbol, active: boolean) => retain?.(turnKey, lease, active), [retain, turnKey]);
	const candidates = useMemo(() => {
		const entries: Candidate[] = [];
		if (!owner) return entries;
  for (const {result,reference} of resultEntries(results?.planningResults??[]).current) {
   for(const ref of [reference,...(reference.supporting??[])]) if(ref.kind==="artifact") entries.push({placement:`result:${result.id}`,reference:{...owner,projectId:ref.projectId,sessionId:ref.sessionId!,kind:"artifact",path:ref.reference,artifactId:ref.artifactId,savedVersion:ref.version||undefined,savedFingerprint:ref.fingerprint}});
  }
		for (const item of items) {
			if (item.kind === "message" && item.role === "assistant" && item.origin === "provider") {
				for (const link of authoredArtifacts(item.text, renderMath)) entries.push({ placement: `${item.id}:${link.offset}`, reference: artifactReference(link.href, owner.hostId)! });
			} else if (item.kind === "activity" && item.activityKind === "system") {
				const render = readRenderRef(item.detail);
				if (render?.artifact) entries.push({ placement: item.id, reference: { ...owner, sessionId: render.artifact.sessionId, projectId: render.artifact.projectId || undefined, kind: "artifact", path: render.artifact.path, artifactId: render.artifact.artifactId, savedVersion: render.artifact.version || undefined, savedFingerprint: render.artifact.fingerprint } });
				const artifact = readArtifactRef(item.detail);
				if (artifact) {
					const sessionId = renderResourceOwner(artifact.url)!;
					entries.push({ placement: item.id, reference: { ...owner, sessionId, kind: "artifact", path: artifact.path, artifactId: artifact.artifactId, savedVersion: artifact.savedVersion, savedFingerprint: artifact.fingerprint } });
				}
			}
		}
		return entries;
	}, [items, results, renderMath, owner?.hostId, owner?.projectId, owner?.sessionId]);
	const owners = useMemo(() => [...new Map(candidates.map(candidate => [ownerKey(candidate.reference), candidate.reference])).values()], [candidates]);
	const [metadata, setMetadata] = useState<Record<string, SessionArtifact[] | undefined>>({});
	const receive = useMemo(() => (key: string, files: SessionArtifact[] | undefined) => setMetadata(previous => previous[key] === files ? previous : { ...previous, [key]: files }), []);
	const placements = useMemo(() => {
		const map = new Map<string, string>();
		for (const item of items) {
			if (item.kind !== "activity" || item.activityKind !== "system") continue;
			const render = readRenderRef(item.detail);
			if (render) {
				const key = JSON.stringify(["render", owner?.hostId, render.path]);
				if (!map.has(key)) map.set(key, item.id);
			}
		}
		for (const candidate of candidates) {
			const resolution = resolveResourceReference(candidate.reference, metadata[ownerKey(candidate.reference)]);
			if (resolution.status !== "resolved") continue;
			const resource = resolution.resource;

			const identity = presentationIdentity(resource);
			if (!map.has(identity)) map.set(identity, candidate.placement);
			// The canonical link names the live document. Suppress its duplicate
			// visual only while it still matches this explicit saved evidence.
			if (resource.version.kind === "saved" && resource.version.fingerprint && resource.version.fingerprint === resource.version.currentFingerprint) {
				const live = resolveResourceReference({ ...candidate.reference, kind: "artifact", savedVersion: undefined }, metadata[ownerKey(candidate.reference)]);
				if (live.status === "resolved") { const key = presentationIdentity(live.resource); if (!map.has(key)) map.set(key, candidate.placement); }
			}
		}
		return map;
	}, [candidates, metadata, items, owner?.hostId]);
	const deferred = useMemo(() => {
		const result = new Set<string>();
		let streaming = false;
		for (const item of items) {
			if (item.kind === "message" && item.role === "assistant" && item.streaming) streaming = true;
			if (streaming && item.kind === "activity" && item.activityKind === "system") result.add(item.id);
		}
		return result;
	}, [items]);
	const value = useMemo(() => ({ placements, deferred, pending: new Set(owners.filter(owner => !metadata[ownerKey(owner)]).map(ownerKey)) }), [placements, deferred, owners, metadata]);
	return <Presentations.Provider value={value}>
		{owners.map(value => <OwnerMetadata key={ownerKey(value)} owner={value} receive={receive} />)}
		<HtmlFrameRetention.Provider value={retainFrame}>{children}</HtmlFrameRetention.Provider>
	</Presentations.Provider>;
}

/** Shared by authored links, explicit presentation events, and result tiles. */
export function useArtifactPresentation(resource: ResolvedResource | undefined, placement: string): boolean {
	const placements = useContext(Presentations);
	if (!resource || !placements) return true;
	if (placements.pending.has(ownerKey(resource)) || placements.deferred.has(placement)) return false;
	const winner = placements.placements.get(presentationIdentity(resource));
	return winner === undefined || winner === placement;
}

/** Legacy renders have their own durable identity; never guess an artifact from a title. */
export function useRenderPresentation(path: string, placement: string): string {
	const context = useContext(Presentations);
	const owner = useChatReferenceOwner();
	return context?.placements.get(JSON.stringify(["render", owner?.hostId, path])) ?? placement;
}
