import type { Root, RootContent } from "mdast";
import { unified } from "unified";
import remarkParse from "remark-parse";
import remarkGfm from "remark-gfm";
import { isRasterImagePath, isSvgPath } from "./image-files";
import { artifactReference, type ResolvedResource } from "./artifact-reference";
import { remarkMath } from "./remark-math";

export type AuthoredArtifact = { href: string; offset: number; layout: "standalone" | "compact" };
const isLink = (node: RootContent) => node.type === "link" || node.type === "linkReference";
const isImage = (node: RootContent) => node.type === "image" || node.type === "imageReference";
const wrapsImage = (node: RootContent) => "children" in node && node.children.some(child => isImage(child as RootContent));

/** Classify authored Markdown nodes before linkification. Never scan code or plain text. */
export function classifyArtifactLinks(tree: Root): AuthoredArtifact[] {
	const result: AuthoredArtifact[] = [];
	const definitions = new Map<string, string>();
	function collect(node: Root | RootContent) {
		if (node.type === "definition" && !definitions.has(node.identifier.toLowerCase())) definitions.set(node.identifier.toLowerCase(), node.url);
		if ("children" in node) for (const child of node.children) collect(child as RootContent);
	}
	collect(tree);
	const hrefOf = (node: RootContent) => "url" in node ? node.url : "identifier" in node ? definitions.get(node.identifier.toLowerCase()) : undefined;
	const eligible = (node: RootContent) => (isImage(node) || isLink(node) && !wrapsImage(node)) && Boolean(artifactReference(hrefOf(node) ?? "", "source"));
	function walk(node: Root | RootContent, compact = false, inert = false, standalone = false) {
		inert ||= ["blockquote", "code", "inlineCode", "math", "inlineMath"].includes(node.type);
		compact ||= node.type === "list" || node.type === "table" || node.type === "footnoteDefinition";
		if (node.type === "paragraph") {
			standalone = !compact && !inert && node.children.some(eligible) && node.children.every(child =>
				eligible(child) || child.type === "text" && /^[\s·|,]*$/.test(child.value));
			if (standalone && node.children.some(isLink)) node.data = { ...node.data, hProperties: { ...node.data?.hProperties, "data-artifact-group": true } };
		}
		if (node.type !== "root") {
			if (inert && isImage(node)) node.data = { ...node.data, hProperties: { ...node.data?.hProperties, "data-artifact-inert": true } };
			if (!inert && eligible(node)) {
				const offset = node.position?.start.offset;
				if (offset !== undefined) {
					const layout = standalone ? "standalone" : "compact";
					result.push({ href: hrefOf(node)!, offset, layout });
					node.data = { ...node.data, hProperties: { ...node.data?.hProperties, "data-artifact-layout": layout, "data-artifact-offset": offset } };
				}
			}
			// A thumbnail linking to a document keeps the destination's navigation.
			if (isLink(node) && wrapsImage(node)) {
				const target = artifactReference(hrefOf(node) ?? "", "source");
				if (!target || !(isRasterImagePath(target.path) || isSvgPath(target.path))) return;
			}
		}
		if ("children" in node) for (const child of node.children) walk(child as RootContent, compact, inert, standalone);
	}
	walk(tree);
	return result;
}
export function remarkArtifactPresentation() {
	return (tree: Root) => { classifyArtifactLinks(tree); };
}
const parser = unified().use(remarkParse).use(remarkGfm);
const mathParser = unified().use(remarkParse).use(remarkGfm).use(remarkMath);
export function authoredArtifacts(text: string, math = false): AuthoredArtifact[] {
	return classifyArtifactLinks((math ? mathParser : parser).parse(text));
}
/** Live replacements are separate presentations, as are saved versions, hosts and owners. */
export function presentationIdentity(resource: ResolvedResource): string {
	return JSON.stringify([resource.identity, resource.version.kind === "live" ? resource.version.currentFingerprint : [resource.version.number, resource.version.fingerprint]]);
}
