import { Marked, marked, type MarkedToken, type Token } from "marked";
import { createElement, memo, type ReactNode } from "react";
import { copyMessage, prose } from "./ChatText";

const nodeLimit = 12000;

// Only a projected excerpt can end halfway through a link destination.
// Handle this during inline lexing so a literal example in code stays intact.
const excerptMarkdown = new Marked({ extensions: [{
	name: "cutLink", level: "inline",
	start: source => source.search(/!?\[/),
	tokenizer(source) {
		const cut = /^!?\[([^\[\]]*)\]\([^)]*$/.exec(source);
		return cut ? { type: "text", raw: cut[0], text: cut[1] } : undefined;
	},
}] });

function withinLimits(text: string, remaining: number) {
	if (remaining <= 0 || text.length > 102400) return false;
	const lines = text.split(/\r\n?|\n/, 2001);
	if (lines.length > 2000) return false;
	// Marked pads sparse rows while lexing. Every column in a table's
	// delimiter line contains a dash. Bound each nonblank block by its
	// widest possible delimiter, including quoted and indented tables.
	let cells = 0, width = 0, height = 0;
	for (const line of lines) {
		if (!line) {
			cells += width * height;
			width = height = 0;
			continue;
		}
		height++;
		if (line.includes("-") && line.includes("|")) {
			const columns = line.split("|").filter(cell => cell.includes("-")).length;
			width = Math.max(width, columns);
		}
		if (cells + width * height > remaining) return false;
	}
	return true;
}

function nodeBudget() {
	let remaining = nodeLimit;
	function charge(count: number) {
		remaining -= count;
		if (remaining < 0) throw new RangeError();
	}
	return { charge, remaining: () => remaining };
}

// Only consume the lexer. Untrusted prose cannot create HTML, navigate
// the WebView or initiate image requests. Link activation goes to the owner.
// Create one renderer per message and call it synchronously for each body
// in source order. Both the sparse-table estimate and actual nodes use the
// remaining allowance. Never share a mutable budget across React renders.
export function createMarkdownRenderer(open?: (href: string) => void, explicit = false) {
	return boundedRenderer(open, explicit, false);
}

// Files use the same limits and allowlist, with semantic headings, scroll
// targets and no destination handler. Keep chat and excerpts unchanged.
export const FileMarkdown = memo(function FileMarkdown({ text, anchor, columns }: { text: string; anchor?: string; columns?: number }) {
	if (!text) return <p>Empty file</p>;
	return boundedRenderer(undefined, false, true, anchor, columns)(text);
});

function boundedRenderer(open: ((href: string) => void) | undefined, explicit: boolean, file: boolean, anchor = "line", columns?: number) {
	const { charge, remaining } = nodeBudget();
	function render(tokens: Token[], listAnchor?: string, root = false): ReactNode[] {
		charge(tokens.length);
		return tokens.map((raw, i) => {
			const token = raw as MarkedToken;
			const children = () => "tokens" in token && token.tokens && render(token.tokens);
			switch (token.type) {
				case "space": case "def": return null;
				case "hr": return <hr key={i} />;
				case "br": return <br key={i} />;
				case "paragraph": return <p key={i}>{children()}</p>;
				case "heading": return file ? createElement("h" + token.depth, { key: i }, children()) : <h3 key={i}>{children()}</h3>;
				case "blockquote": return <blockquote key={i}>{children()}</blockquote>;
				case "codespan": return <code className={file ? undefined : "inline-code"} key={i}>{token.text}</code>;
				case "code": return <pre tabIndex={open || file ? 0 : undefined} key={i}><code>{token.text}</code></pre>;
				case "strong": return <strong key={i}>{children()}</strong>;
				case "em": return <em key={i}>{children()}</em>;
				case "del": return <del key={i}>{children()}</del>;
				case "list": {
					const List = token.ordered ? "ol" : "ul";
					return <List key={i} start={token.start || undefined}>{render(token.items, root ? anchor + "-" + i : undefined)}</List>;
				}
				case "list_item": return <li key={i} data-anchor={listAnchor && listAnchor + "-" + i}>
					{token.task && (token.checked ? "☑ " : "☐ ")}{children()}
				</li>;
				case "table": {
					// Each row and cell creates an element even without inline tokens.
					charge((1 + token.rows.length) * (1 + token.header.length));
					return <div key={i} className="table-scroll" tabIndex={open || file ? 0 : undefined}><table>
						{!(columns && root && !i) && <thead><tr>{token.header.map((c, j) => <th key={j}>{render(c.tokens)}</th>)}</tr></thead>}
						<tbody>{token.rows.map((row, j) => <tr key={j}>{row.map((c, k) =>
							<td key={k}>{render(c.tokens)}</td>)}</tr>)}</tbody>
					</table></div>;
				}
				case "link": case "image": {
					if (!open) return !file && token.text === token.href ? token.text : children() || token.text;
					if (explicit && (token.type === "image" || !token.raw.startsWith("["))) return token.raw;
					const href = token.href;
					const label = token.text !== href && token.raw.startsWith("[") && token.tokens?.every(part => part.type === "text")
						? prose(token.text, charge) : token.text;
					return /^(https?|ao):\/\//i.test(href) ? <button key={i} className="ghost document-link" data-destination={href}
						onClick={() => open(href)}>{label || href}</button> : token.raw;
				}
				case "text": return token.tokens ? <span key={i}>{children()}</span> :
					file || token.escaped ? token.text : prose(token.text, charge);
				case "escape":
					// Marked treats a Windows path separator before a colon as
					// a Markdown escape. Keep it when it belongs to the path.
					return !file && token.text === ":" && /\\[^\\\s]+$/.test(tokens[i - 1]?.raw ?? "") ? token.raw : token.text;
				default: return token.raw;
			}
		});
	}
	return (text: string) => {
		// Keep pathological markup selectable without building a huge element tree.
		// Marked needs a delimiter to parse continued rows. The synthetic
		// header is never rendered, including on literal fallback.
		const input = columns ? "| ".repeat(columns) + "|\n" + "|-".repeat(columns) + "|\n" + text : text;
		if (withinLimits(input, remaining()) && (!file || text.split("**", 1001).length <= 1000)) {
			try {
				const tokens = open || file ? marked.lexer(input) : excerptMarkdown.lexer(input);
				if (columns && tokens[0]?.type !== "table") throw new RangeError();
				if (!file) return render(tokens, undefined, !!columns);
				// Keep the ordered anchor set flat. Long lists reflow item by item.
				charge(tokens.length);
				return render(tokens, undefined, true).map((node, i) => node != null &&
					<div data-anchor={tokens[i].type === "list" ? undefined : anchor + "-" + i} key={i}>{node}</div>);
			} catch { /* literal fallback */ }
		}
		return <p className="literal" data-anchor={file ? anchor : undefined}>{text}</p>;
	};
}

export const Markdown = memo(function Markdown({ text, open, explicitLinks = false, columns }: {
	text: string; open: (href: string) => void; explicitLinks?: boolean; columns?: number;
}) {
	return boundedRenderer(open, explicitLinks, false, undefined, columns)(text);
});

// Pending prompts and queued messages are plain text. Use the lexer only
// to locate prose, preserving the original markers, spacing and line breaks.
export const PlainPrompt = memo(function PlainPrompt({ text }: { text: string }) {
	if (!text.includes(":") || !withinLimits(text, nodeLimit)) return text;
	const { charge } = nodeBudget();
	function plain(source: string, tokens: Token[]): ReactNode {
		charge(tokens.length);
		let start = 0;
		const parts = tokens.map(token => {
			const at = source.indexOf(token.raw, start);
			if (at < 0) throw new RangeError();
			const before = source.slice(start, at);
			start = at + token.raw.length;
			const children = token.type === "list" ? token.items :
				token.type !== "link" && token.type !== "image" && "tokens" in token && token.tokens;
			return [before, children ? plain(token.raw, children) :
				token.type === "text" && !token.escaped ? prose(token.raw, charge) : token.raw];
		});
		return [...parts, source.slice(start)];
	}
	try {
		return <span onCopy={copyMessage}>{plain(text, marked.lexer(text))}</span>;
	} catch { return text; }
});

// Keep just the first block in the accessibility tree. Never put a link,
// a scrollable table or a focusable code block inside a clipped excerpt.
export function markdownPreview(text: string) {
	let more = false;
	// Bound even a single enormous paragraph. The final two-line fit is
	// measured in the reader, including the actual type scale and width.
	let remaining = 384;
	const { charge } = nodeBudget();
	function inline(tokens: Token[]): ReactNode {
		const nodes: ReactNode[] = [];
		for (const raw of tokens) {
			if (remaining <= 0) { more = true; break; }
			charge(1);
			const token = raw as MarkedToken;
			const children = () => "tokens" in token && token.tokens && inline(token.tokens);
			const i = nodes.length;
			switch (token.type) {
				case "strong": nodes.push(<strong key={i}>{children()}</strong>); break;
				case "em": nodes.push(<em key={i}>{children()}</em>); break;
				case "del": nodes.push(<del key={i}>{children()}</del>); break;
				case "list": nodes.push(inline(token.items.slice(0, 1))); break;
				case "table": nodes.push(inline(token.header[0].tokens)); break;
				case "br": more = true; nodes.push(" "); break;
				case "html": more = true; break;
				default: {
					if (token.type === "link" || token.type === "image") more = true;
					const literal = token.type === "link" && (token.text === token.href || !token.raw.startsWith("["));
					if (!literal && "tokens" in token && token.tokens) nodes.push(children());
					else if ("text" in token) {
						const value = token.text.slice(0, remaining);
						if (token.type === "codespan") nodes.push(<code className="inline-code" key={i}>{value}</code>);
						else if (token.type === "text" && !token.escaped) nodes.push(prose(value, charge));
						else nodes.push(value);
						remaining -= token.text.length;
						if (remaining < 0) more = true;
					}
				}
			}
		}
		return nodes;
	}
	if (withinLimits(text, nodeLimit)) {
		try {
			const blocks = marked.lexer(text).filter(t => t.type !== "space" && t.type !== "def");
			more = blocks.length !== 1 || blocks[0].type !== "paragraph";
			const content = inline(blocks.slice(0, 1));
			return { content, more };
		} catch { /* The full renderer handles the literal fallback. */ }
	}
	return { content: null, more: true };
}
