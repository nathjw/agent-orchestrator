import { ChevronDown } from "lucide-react";
import { useCallback, useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { PairedClient, Session } from "./client";
import { instance } from "./discovery";
import { artifactReference, useEvidence } from "./Evidence";
import { copyMessage } from "./ChatText";
import { Markdown, markdownPreview } from "./Markdown";
import { responseSource, type ResponsePin } from "./ReplyReader";
import { TextSections } from "./TextSections";
import { inlineSource, TextWindows } from "./textWindows";
import { PortalSheets, Sheet } from "./Surface";
import { useReadingAnchor, useView, type Scope } from "./Workspace";

function FullText({ scope, text, client, sections, kind }: { kind: string; scope: Scope; text: string; client?: PairedClient; sections?: ResponsePin }) {
	const windows = useMemo(() => sections ? client && new TextWindows(responseSource(client, sections)) :
		text.length > 16384 ? new TextWindows(inlineSource(text)) : undefined,
		[client, sections?.ref.token, sections?.ref.bytes, sections?.handle, sections?.owner, sections?.sequence, text]);
	const saved = useReadingAnchor()?.item;
	const prefix = scope.version + "-";
	const index = saved?.startsWith(prefix) && /^(\d+)(?:-\d+)?$/.exec(saved.slice(prefix.length))?.[1];
	const { open, viewer } = useEvidence(scope, client);
	const [link, inspect] = useState("");
	const openFile = useRef(open);
	openFile.current = open;
	const handle = client?.scope.handle;
	const visit = useCallback((href: string) => {
		const file = handle && artifactReference(handle, href);
		if (file) openFile.current(file);
		else inspect(href);
	}, [handle]);
	return <>
		<article className="document">{windows ?
			<TextSections windows={windows} open={visit} anchor={scope.version} initial={index ? Number(index) : undefined}
				ending={sections?.ref.truncated ?
				"End of stored response · Truncated by host" : sections?.ref.partial ? "End of stored response · Partial" : "End of " + kind} /> :
			sections ? <small>Reconnect to read this response.</small> : <Markdown text={text} open={visit} />}</article>
		<PortalSheets.Provider value={{}}>
			{viewer}
			{link && <Sheet title="Link destination" small close={() => inspect("")}>
				<label>Address · select to copy<textarea readOnly value={link} onFocus={e => e.target.select()} /></label>
			</Sheet>}
		</PortalSheets.Provider>
	</>;
}

export function EvidenceText({ lead, client, pin, kind, text, description, sections, hasTurn }: {
	sections?: ResponsePin; hasTurn?: boolean;
	lead: Session; client?: PairedClient; pin: string; kind: "review" | "response" | "excerpt"; text: string; description: string;
}) {
	const scope = { project: lead.projectId ?? "", instance: instance(lead), form: "evidence-text", version: pin };
	const [expanded, expand] = useView(scope, kind, false);
	const { content, more } = useMemo(() => sections || text.length > 16384 ? { more: true, content: null } : markdownPreview(text), [text, sections]);
	const [clipped, clip] = useState(false);
	const [focused, focus] = useState(false);
	const excerpt = useRef<HTMLDivElement>(null);
	const id = useId();
	// A single paragraph may fit on the inner display but wrap on the cover.
	useLayoutEffect(() => {
		const el = excerpt.current;
		if (expanded || more || !el) return;
		const measure = () => clip(el.scrollHeight > el.clientHeight || kind === "excerpt" && el.textContent !== text);
		measure();
		if (typeof ResizeObserver === "undefined") return;
		const observer = new ResizeObserver(measure);
		observer.observe(el);
		return () => observer.disconnect();
	}, [expanded, more, text, kind]);
	if (!sections && !text.trim()) return null;
	// A fold can make an excerpt fit. Keep the active control until focus leaves it.
	const toggle = expanded || more || clipped || focused;
	return <div className="evidence-text" onCopy={copyMessage}>
		{!expanded && content && <div ref={excerpt} className="excerpt">{content}</div>}
		{toggle && <button className="inline-action read-evidence" aria-expanded={expanded} aria-controls={expanded ? id : undefined}
			aria-description={description} data-anchor={"read/" + pin} data-destination={pin}
			onFocus={() => focus(true)} onBlur={() => focus(false)} onClick={() => expand(expanded ? undefined : true)}>
			{expanded ? "Collapse " : kind === "excerpt" ? "Show " : "Read full "}{kind}<ChevronDown />
		</button>}
		{expanded && <div id={id} key={pin} data-anchor={sections || text.length > 16384 ? undefined : "body/" + pin}>
			{hasTurn && <small>Use View turn for the full response.</small>}
			<FullText {...{ scope, text, client, sections, kind }} />
			{kind === "excerpt" && <details><summary>Excerpt text · select to copy</summary>
				<div className="original-text">{text}</div></details>}
		</div>}
	</div>;
}
