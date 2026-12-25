import { formatSource, type Session } from "./workflow-session";
import type { QueryClient } from "@tanstack/react-query";
import type { components } from "../../api/schema";

export const sourceFileRequirement = "Analyses files you provide · At least one file required";

export type Definition = components["schemas"]["WorkflowDefinition"];
export type Catalogue = components["schemas"]["ControllersWorkflowCatalogue"];

export function familyOf(ref: string) {
	return ref.replace(/@\d+$/, "");
}

export function versionOf(ref: string) {
	return Number(/^[a-zA-Z][a-zA-Z0-9_.-]{0,100}@([1-9][0-9]{0,8})$/.exec(ref)?.[1]) || 0;
}

export function workflowName(ref: string, definition?: Definition) {
	const label = definition?.initialDetails?.name || definition?.family?.name;
	if (label?.trim()) return label;
	const name = ref.replace(/@\d+$/, "").replace(/^(ao|team)\./, "").replace(/[-_.]+/g, " ");
	return name.charAt(0).toUpperCase() + name.slice(1) || "Untitled workflow";
}

export type WorkflowDocument = Session | {
	definition: Definition;
	base?: string;
	sourceRef?: string;
	example?: boolean;
	// Local identity survives edits to the revision inside the document.
	localId?: string;
};

export const draftKey = (host: string, project: string) => ["workflow-local-drafts", host, project];

export function rememberDraft(cache: QueryClient, key: string[], draft: WorkflowDocument) {
	cache.setQueryData<WorkflowDocument[]>(key, (current = []) => [
		draft, ...current.filter((item) => item.localId !== draft.localId),
	]);
}

export function nextVersion(ref: string, taken: string[]) {
	const id = familyOf(ref);
	let highest = versionOf(ref);
	for (const other of taken) if (familyOf(other) === id) highest = Math.max(highest, versionOf(other));
	if (highest && highest < 999999999) return id + "@" + (highest + 1);
	return undefined;
}

export function projectRef(name: string, taken: string[]) {
	const slug = name.normalize("NFKD").toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "");
	const prefix = "team." + (slug || "workflow").slice(0, 86);
	const ids = new Set(taken.map(familyOf));
	let id = prefix;
	for (let i = 2; ids.has(id); i++) id = prefix + "-" + i;
	return id + "@1";
}

export function newWorkflow(id: string, template?: Definition, name?: string) {
	const doc = template ? JSON.parse(template.document ?? template.source) : {
		apiVersion: "ao/v1", inputs: { prompt: "Text", files: "Artifact[]" }, outputs: {}, steps: [],
	};
	return {
		localId: crypto.randomUUID(),
		base: template?.published ? template.ref : undefined,
		sourceRef: template?.ref,
		definition: {
			ref: id, revision: 0, published: false,
			initialDetails: name ? { name: name.trim(), description: template?.initialDetails?.description ?? template?.family?.description ?? "" } : template?.initialDetails,
			document: JSON.stringify({ ...doc, id }),
			source: formatSource({ ...doc, id }),
		},
	};
}
