import { marked, type MarkedToken, type Token } from "marked";
import { memo, type ReactNode } from "react";

const nodeLimit = 12000;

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

// Only consume the lexer. Untrusted prose cannot create HTML, navigate
// the WebView or initiate image requests. Link activation goes to the owner.
// Create one renderer per message and call it synchronously for each body
// in source order. Both the sparse-table estimate and actual nodes use the
// remaining allowance. Never share a mutable budget across React renders.
export function createMarkdownRenderer(open: (href: string) => void, explicit = false) {
	let remaining = nodeLimit;
	function charge(count: number) {
		remaining -= count;
		if (remaining < 0) throw new RangeError();
	}
	function render(tokens: Token[]): ReactNode {
		charge(tokens.length);
		return tokens.map((raw, i) => {
			const token = raw as MarkedToken;
			const children = () => "tokens" in token && token.tokens && render(token.tokens);
			switch (token.type) {
				case "space": case "def": return null;
				case "hr": return <hr key={i} />;
				case "br": return <br key={i} />;
				case "paragraph": return <p key={i}>{children()}</p>;
				case "heading": return <h3 key={i}>{children()}</h3>;
				case "blockquote": return <blockquote key={i}>{children()}</blockquote>;
				case "codespan": return <code key={i}>{token.text}</code>;
				case "code": return <pre tabIndex={0} key={i}><code>{token.text}</code></pre>;
				case "strong": return <strong key={i}>{children()}</strong>;
				case "em": return <em key={i}>{children()}</em>;
				case "del": return <del key={i}>{children()}</del>;
				case "list": {
					const List = token.ordered ? "ol" : "ul";
					return <List key={i} start={token.start || undefined}>{render(token.items)}</List>;
				}
				case "list_item": return <li key={i}>{token.task && (token.checked ? "☑ " : "☐ ")}{children()}</li>;
				case "table": {
					// Each row and cell creates an element even without inline tokens.
					charge((1 + token.rows.length) * (1 + token.header.length));
					return <div key={i} className="table-scroll" tabIndex={0}><table>
						<thead><tr>{token.header.map((c, j) => <th key={j}>{render(c.tokens)}</th>)}</tr></thead>
						<tbody>{token.rows.map((row, j) => <tr key={j}>{row.map((c, k) =>
							<td key={k}>{render(c.tokens)}</td>)}</tr>)}</tbody>
					</table></div>;
				}
				case "link": case "image": {
					if (explicit && (token.type === "image" || !token.raw.startsWith("["))) return token.raw;
					const href = token.href;
					return /^(https?|ao):\/\//i.test(href) ? <button key={i} className="ghost document-link" data-destination={href}
						onClick={() => open(href)}>{token.text || href}</button> : token.raw;
				}
				case "text": return token.tokens ? <span key={i}>{children()}</span> : token.text;
				case "escape": return token.text;
				default: return token.raw;
			}
		});
	}
	return (text: string) => {
		// Keep pathological markup selectable without building a huge element tree.
		if (withinLimits(text, remaining)) {
			try { return render(marked.lexer(text)); } catch { /* literal fallback */ }
		}
		return <p className="literal">{text}</p>;
	};
}

export const Markdown = memo(function Markdown({ text, open, explicitLinks = false }: {
	text: string; open: (href: string) => void; explicitLinks?: boolean;
}) {
	return createMarkdownRenderer(open, explicitLinks)(text);
});
