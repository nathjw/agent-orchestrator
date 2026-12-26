import type { Catalogue, Definition } from "./workflow-definitions";
import { record, workflowGraph, type Graph } from "./workflow-graph";
import { label } from "./workflow-language";
import type { Fields } from "./workflow-session";

export const chooseFile = "Choose the file to present";

// Display both names when formatting could hide which exact key was pinned.
export function outputName(key: string) {
	const title = label(key);
	return title === key || title.toLowerCase() === key ? title : title + " (" + key + ")";
}

export function presentationText(choice: Pick<Definition, "deliverable" | "needsDeliverable">) {
	if (choice.needsDeliverable) return chooseFile;
	if (choice.deliverable) return "Present for acceptance · " + outputName(choice.deliverable);
	return undefined;
}

// Draft hints only. Preview, publication, Try and task launch use the
// compiler's selection. Never write an implicit choice into the document.
export function draftOutputs(doc: Fields, catalogue?: Catalogue, graph?: Graph) {
	const files = Object.entries(record(doc.outputs)).filter(([, type]) => type === "Artifact").map(([key]) => key);
	const explicit = Object.hasOwn(doc, "deliverable");
	const key = typeof doc.deliverable === "string" ? doc.deliverable : "";
	const nodes = (graph ?? workflowGraph(doc))?.nodes;
	const native = record(doc.signals).planAccepted === "Acceptance" || !!nodes && [...nodes.values()].some(({ value, kind }) => {
		const call = catalogue?.calls?.[String(value.call)];
		return kind === "event" || kind === "wait" || kind === "action" || value.session === "lead" || call?.lead || call?.reactive;
	});
	const invalid = explicit && (!files.includes(key) || native);
	const deliverable = invalid || native ? undefined : explicit ? key : files.length === 1 ? files[0] : undefined;
	return { files, native, explicit, invalid, deliverable, needsDeliverable: !native && !explicit && files.length > 1 };
}
