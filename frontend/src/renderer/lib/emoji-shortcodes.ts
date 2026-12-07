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
		function walk(node: Root | RootContent) {
			// Autolinks display the destination itself, which must remain readable verbatim.
			if (node.type === "link" && node.children.length === 1 &&
				node.children[0].type === "text" && node.children[0].value === node.url) return;
			if (node.type === "text") node.value = replaceEmojiShortcodes(node.value);
			else if ("children" in node) node.children.forEach(walk);
		}
		walk(tree);
	};
}
