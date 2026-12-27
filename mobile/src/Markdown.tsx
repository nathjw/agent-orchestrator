import { marked, type MarkedToken, type Token } from "marked";
import { memo, type ReactNode } from "react";

// Only consume the lexer. Untrusted prose cannot create HTML, navigate
// the WebView or initiate image requests. Link activation goes to the owner.
function documentNodes(text: string, open: (href: string) => void, explicit: boolean) {
	let remaining = 12000;
	function render(tokens: Token[]): ReactNode {
		if ((remaining -= tokens.length) < 0) throw new RangeError();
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
				case "table": return <div key={i} className="table-scroll" tabIndex={0}><table>
					<thead><tr>{token.header.map((c, j) => <th key={j}>{render(c.tokens)}</th>)}</tr></thead>
					<tbody>{token.rows.map((row, j) => <tr key={j}>{row.map((c, k) =>
						<td key={k}>{render(c.tokens)}</td>)}</tr>)}</tbody>
				</table></div>;
				case "link": case "image": {
					if (explicit && (token.type === "image" || !token.raw.startsWith("["))) return token.raw;
					const href = token.href;
					return /^(https?|ao):\/\//i.test(href) ? <button key={i} className="ghost document-link"
						onClick={() => open(href)}>{token.text || href}</button> : token.raw;
				}
				case "text": return token.tokens ? <span key={i}>{children()}</span> : token.text;
				case "escape": return token.text;
				default: return token.raw;
			}
		});
	}
	return render(marked.lexer(text));
}

export const Markdown = memo(function Markdown({ text, open, explicitLinks = false }: {
	text: string; open: (href: string) => void; explicitLinks?: boolean;
}) {
	// Keep pathological markup selectable without building a huge element tree.
	if (text.length <= 102400 && text.split("\n", 2001).length <= 2000) {
		try { return documentNodes(text, open, explicitLinks); } catch { /* literal fallback */ }
	}
	return <p className="literal">{text}</p>;
});
