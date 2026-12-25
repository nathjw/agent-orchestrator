import { formatSource, type Session } from "./workflow-session";
import type { QueryClient } from "@tanstack/react-query";
import type { components } from "../../api/schema";

export type Definition = components["schemas"]["WorkflowDefinition"];
export type Catalogue = components["schemas"]["ControllersWorkflowCatalogue"];

export function familyOf(ref: string) {
	return ref.split("@")[0];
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

export function newWorkflow(taken: string[], template?: Definition) {
	const original = template && /^[a-zA-Z][a-zA-Z0-9_.-]{0,100}@[1-9][0-9]{0,8}$/.test(template.ref)
		? template.ref : "team.new@1";
	const name = original.replace(/^ao\./, "team.").replace(/@\d+$/, "");
	let version = Number(original.split("@")[1]) || 1;
	const unavailable = new Set(taken);
	if (template) unavailable.add(original);
	while (unavailable.has(name + "@" + version)) version = version === 999999999 ? 1 : version + 1;
	const id = name + "@" + version;
	const doc = template ? JSON.parse(template.document ?? template.source) : {
		apiVersion: "ao/v1", inputs: { prompt: "Text", files: "Artifact[]" }, outputs: {}, steps: [],
	};
	return {
		localId: crypto.randomUUID(),
		base: template?.published ? template.ref : undefined,
		definition: {
			ref: id, revision: 0, published: false, presets: template?.presets,
			document: JSON.stringify({ ...doc, id }),
			source: formatSource({ ...doc, id }),
		},
	};
}
