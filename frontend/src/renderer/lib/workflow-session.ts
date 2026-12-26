import { dump } from "js-yaml";
import type { Definition, WorkflowDocument } from "./workflow-definitions";

export type Fields = { [key: string]: Value };
export type Value = string | number | boolean | Fields | Value[];
export const isRecord = (v: Value | undefined): v is Fields => !!v && typeof v === "object" && !Array.isArray(v);

// Only a workflow input can wrap its type in a boundary descriptor.
export function inputType(value: Value) {
	return isRecord(value) && typeof value.type === "string" ? value.type : value;
}

// Only the host imports YAML. The renderer reads its JSON projection and
// serialises edits, quoting strings so YAML scalar resolution cannot retype them.
export function projection(source?: string): Fields | undefined {
	if (!source) return;
	try {
		const d: Value = JSON.parse(source);
		return isRecord(d) ? d : undefined;
	} catch {
		return undefined;
	}
}

export function formatSource(doc: unknown) {
	return dump(doc, { lineWidth: -1, noRefs: true, forceQuotes: true, quotingType: '"' });
}

type Frame = {
	definition: Definition;
	selection: string;
	lastParsed?: Definition;
};
export type Session = Frame & {
	localId: string;
	example?: boolean;
	base?: string;
	sourceRef?: string;
	saved?: Definition;
	yaml: boolean;
	past: Frame[];
	future: Frame[];
	conflict?: string;
};

export function openSession(opened: WorkflowDocument): Session {
	if ("past" in opened) return opened;
	const d = opened.definition;
	const doc = projection(d.document);
	const definition = doc ? {
		...d, document: JSON.stringify(doc), source: projection(d.source) ? formatSource(doc) : d.source,
	} : d;
	return {
		definition, example: opened.example, localId: opened.localId ?? crypto.randomUUID(),
		sourceRef: opened.sourceRef,
		base: opened.base ?? (opened.localId || opened.example ? undefined : d.ref),
		saved: opened.localId ? undefined : definition,
		lastParsed: doc ? definition : undefined,
		selection: "$", yaml: !doc, past: [], future: [],
	};
}

export function dirty(s: Session) {
	const d = s.definition;
	return !s.saved || s.saved.ref !== d.ref || s.saved.source !== d.source;
}

// The daemon canonicalises object keys. Ignore key order when matching
// anonymous steps, but keep list order and distinguish literal values.
export function identityOf(value: Value) {
	return JSON.stringify(value, (_, item) => isRecord(item)
		? Object.fromEntries(Object.entries(item).sort(([a], [b]) => a.localeCompare(b)))
		: item);
}

// Keep a selected row attached to the same sibling through moves. Fall
// back to its enclosing group on deletion or ambiguous imported identities.
export function recoverSelection(path: string, previous: Fields | undefined, next: Fields, structural = false) {
	let before: Value | undefined = previous;
	let after: Value = next;
	const resolved = ["$"];
	for (let key of path.split(".").slice(1)) {
		if (Array.isArray(before) && Array.isArray(after)) {
			const row: Value = before[Number(key)];
			const identity = isRecord(row) && typeof row.id === "string" ? row.id : undefined;
			const fingerprint = identity ? undefined : identityOf(row);
			const matches: Value[] = after.filter((item) => identity
				? isRecord(item) && item.id === identity
				: identityOf(item) === fingerprint);
			let index: number = matches.length === 1 ? after.indexOf(matches[0]) : -1;
			// A field change may rename the current step, or change a
			// condition without an ID. Imported lists have no such guarantee.
			if (index < 0 && before.length === after.length &&
				(structural || identityOf(before) === identityOf(after))) index = Number(key);
			if (index < 0) break;
			before = row;
			after = after[index];
			key = String(index);
		} else if (isRecord(before) && isRecord(after) && Object.hasOwn(after, key)) {
			before = before[key];
			after = after[key];
		} else break;
		resolved.push(key);
	}
	return resolved.join(".");
}

function frame({ definition, selection, lastParsed }: Frame): Frame {
	return { definition, selection, lastParsed };
}

// Revision authority belongs to the acknowledged identity, never to an
// undo frame or another local copy of a template.
function revisionFor(s: Session, ref: string) {
	return s.saved?.ref === ref ? s.saved.revision : 0;
}

function restore(s: Session, next: Frame): Session {
	const d = next.definition;
	const revision = revisionFor(s, d.ref);
	const initialDetails = revision ? undefined : d.initialDetails;
	return {
		...s, ...next, definition: { ...d, revision, initialDetails },
		yaml: s.yaml || !d.document,
		conflict: d.ref === s.definition.ref ? s.conflict : undefined,
	};
}

export function transact(s: Session, definition: Definition, merge = false, selectedPath?: string): Session {
	const doc = projection(definition.document);
	const lastParsed = doc ? definition : s.lastParsed;
	const selection = selectedPath ?? (doc ? recoverSelection(s.selection, projection(s.lastParsed?.document), doc, true) : s.selection);
	return restore({
		...s, past: merge ? s.past : [...s.past.slice(-49), frame(s)], future: [],
	}, { definition, selection, lastParsed });
}

export function travel(s: Session, redo = false): Session {
	const from = redo ? s.future : s.past;
	const next = from.at(-1);
	if (!next) return s;
	return restore({
		...s,
		past: redo ? [...s.past, frame(s)] : s.past.slice(0, -1),
		future: redo ? s.future.slice(0, -1) : [...s.future, frame(s)],
	}, next);
}

export type EditTarget = { selection: string; inPlace?: boolean };

export function editFields(s: Session, next: Fields, merge = false, selectedPath?: string) {
	return transact(s, {
		...s.definition, ref: typeof next.id === "string" ? next.id : "",
		source: formatSource(next), document: JSON.stringify(next),
	}, merge, selectedPath);
}

export function parsed(s: Session, result: Definition): Session {
	const doc = projection(result.document);
	if (!doc) return s;
	// Validation returns normalised YAML. Keep the exact submitted source,
	// including comments, until a structural change or explicit publication.
	const definition = { ...s.definition, ref: result.ref, revision: revisionFor(s, result.ref), document: result.document };
	return {
		...s, definition, lastParsed: definition,
		conflict: s.conflict === result.ref ? s.conflict : undefined,
		selection: recoverSelection(s.selection, projection(s.lastParsed?.document), doc),
	};
}

export function acknowledge(s: Session, saved: Definition, submitted = s.definition): Session {
	if (saved.published) return openSession({ definition: saved });
	const base = { ...s, base: s.sourceRef && s.base === s.sourceRef ? s.base : saved.ref, saved, conflict: undefined };
	if (s.definition !== submitted) {
		// Typing during a direct YAML save moves the submitted text into
		// history. Apply the acknowledged identity to that frame and any
		// later raw edits, keeping their sources and selections intact.
		function reconcile(entry: Frame): Frame {
			if (entry.definition.document) return entry;
			const definition = entry.definition === submitted ? saved : { ...entry.definition, ref: saved.ref };
			return { ...entry, definition, lastParsed: saved.document ? saved : entry.lastParsed };
		}
		const start = s.past.findIndex((entry) => entry.definition === submitted);
		if (start >= 0) base.past = s.past.map((entry, i) => i < start ? entry : reconcile(entry));
		return restore(base, reconcile(frame(s)));
	}
	const definition = { ...saved, document: saved.document ?? s.definition.document };
	return parsed({ ...base, definition }, definition);
}
