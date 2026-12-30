import type { ClipboardEvent, ReactNode } from "react";
import { emojiForShortcode } from "../../frontend/src/renderer/lib/emoji-shortcodes";

// Only called for prose tokens. Keep path components, file extensions,
// assignments and command lines literal even outside Markdown code.
const command = /^\s*(?:[$%>]\s|\/\S+\s|\.\.?\/\S+\s|(?:echo|printf|git|gh|ao|npm|pnpm|yarn|npx|curl|rg|grep|node|python3?|bash|sh)\s|\S+\s+--?\w)/;
const shortcode = /(?<![\p{L}\p{N}_.@=/#\\-]):[\w+-]+:(?![\p{L}\p{N}_/\\-]|\.[\p{L}\p{N}_])/gu;

export function prose(text: string, charge: (count: number) => void) {
	if (!text.includes(":")) return text;
	const nodes: ReactNode[] = [];
	let start = 0;
	for (const line of text.matchAll(/[^\n]+/g)) {
		if (command.test(line[0])) continue;
		for (const match of line[0].matchAll(shortcode)) {
			const emoji = emojiForShortcode(match[0]);
			if (!emoji) continue;
			charge(2);
			const at = line.index + match.index;
			nodes.push(text.slice(start, at), <span key={at} data-shortcode={match[0]}>{emoji}</span>);
			start = at + match[0].length;
		}
	}
	return start ? [...nodes, text.slice(start)] : text;
}

// Only reverse substitutions made by the renderer. An identical emoji
// typed alongside a shortcode must survive both selection and quoting.
export function sourceSelection(range: Range, displayed: string) {
	const parent = range.commonAncestorContainer;
	const single = (parent instanceof Element ? parent : parent.parentElement)?.closest<HTMLElement>("[data-shortcode]");
	if (single && displayed === single.textContent) return single.dataset.shortcode!;
	if (!(parent instanceof Element) || !parent.querySelector("[data-shortcode]")) return displayed;
	// Range.toString() drops layout whitespace. Walk the selected text in
	// order, keeping the browser's own line breaks, spaces and table tabs.
	const walker = document.createTreeWalker(range.cloneContents(), NodeFilter.SHOW_TEXT);
	let cursor = 0, start = 0, result = "";
	for (let node = walker.nextNode(); node; node = walker.nextNode()) {
		const source = node.parentElement?.dataset.shortcode;
		for (const [word] of (node.textContent ?? "").matchAll(/\S+/g)) {
			const at = displayed.indexOf(word, cursor);
			if (at < 0) return displayed;
			cursor = at + word.length;
			if (source && word === emojiForShortcode(source)) {
				result += displayed.slice(start, at) + source;
				start = cursor;
			}
		}
	}
	return result + displayed.slice(start);
}

export function copyMessage(event: ClipboardEvent) {
	const selection = window.getSelection();
	if (event.defaultPrevented || !selection?.rangeCount || selection.isCollapsed) return;
	const range = selection.getRangeAt(0);
	const parent = range.commonAncestorContainer;
	if (!event.currentTarget.contains(parent)) return;
	// Selecting just the literal should never copy Markdown delimiters.
	if ((parent instanceof Element ? parent : parent.parentElement)?.closest("code")) return;
	const displayed = selection.toString();
	// Even a selection spanning the whole message excludes hidden Markdown
	// such as link destinations and reference definitions.
	const text = sourceSelection(range, displayed);
	if (text === displayed) return;
	event.preventDefault();
	event.clipboardData.setData("text/plain", text);
}
