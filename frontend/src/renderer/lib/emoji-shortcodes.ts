import { nameToEmoji } from "gemoji";
import type { Root, RootContent } from "mdast";

const SHORTCODE = /:([\w+-]+):/g;

export function emojiForShortcode(shortcode: string): string | undefined {
	const name = shortcode.slice(1, -1);
	return Object.hasOwn(nameToEmoji, name) ? nameToEmoji[name] : undefined;
}

export function replaceEmojiShortcodes(text: string): string {
	return text.replace(SHORTCODE, (shortcode) => emojiForShortcode(shortcode) ?? shortcode);
}

/** Display-only conversion: code, math, HTML and link destinations stay literal. */
export function remarkEmojiShortcodes() {
	return (tree: Root) => {
		const definitions = new Map<string, string>();
		function collectDefinitions(node: Root | RootContent) {
			if (node.type === "definition" && !definitions.has(node.identifier)) definitions.set(node.identifier, node.url);
			if ("children" in node) node.children.forEach(collectDefinitions);
		}
		collectDefinitions(tree);

		function walk(node: Root | RootContent) {
			// Literal destination labels stay readable, including GFM's implicit
			// http:// prefix and links resolved through a reference definition.
			if ((node.type === "link" || node.type === "linkReference") && node.children.every(child => child.type === "text")) {
				const label = node.children.map(child => child.type === "text" ? child.value : "").join("");
				const destination = node.type === "link" ? node.url : definitions.get(node.identifier);
				if (destination === label || /^www\./i.test(label) && destination === `http://${label}`) return;
			}
			if (node.type === "text") node.value = replaceEmojiShortcodes(node.value);
			else if ("children" in node) node.children.forEach(walk);
		}
		walk(tree);
	};
}
