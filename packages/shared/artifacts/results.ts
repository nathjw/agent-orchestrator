/** Explicit hierarchy only: registration, filenames and timestamps never imply importance. */
export const SUPPORT_PREVIEW_LIMIT = 4;
export type ResultReference = {
	kind: "artifact" | "response" | "proposal";
	reference: string;
	sessionId?: string;
	projectId?: string;
	artifactId?: string;
	conversationId?: string;
	turnId?: string;
	version?: number;
	fingerprint?: string;
	caption?: string;
	group?: string;
	supporting?: ResultReference[];
};
export type ResultRecord = { id: string; current: boolean; turnId?: string; references: ResultReference[] };
export const resultReferenceKey = (ref: ResultReference) =>
	JSON.stringify([ref.projectId, ref.sessionId, ref.kind, ref.artifactId || ref.reference]);
/** A later explicit declaration replaces only the same primary identity. Other primaries survive. */
export function resultEntries<T extends ResultRecord>(results: T[]) {
	const current = new Map<string, { result: T; reference: ResultReference }>();
	const history: { result: T; reference: ResultReference }[] = [];
	for (const result of results)
		for (const reference of result.references) {
			const entry = { result, reference };
			if (!result.current) {
				history.push(entry);
				continue;
			}
			const key = resultReferenceKey(reference),
				prior = current.get(key);
			if (prior) history.push(prior);
			current.delete(key);
			current.set(key, entry);
		}
	return { current: [...current.values()], history };
}
export function evidenceGroups(refs: ResultReference[]) {
	const groups = new Map<string, ResultReference[]>();
	for (const ref of refs) {
		const key = ref.group || "Supporting evidence";
		const group = groups.get(key) ?? [];
		group.push(ref);
		groups.set(key, group);
	}
	return [...groups].map(([label, references]) => ({ label, references }));
}
