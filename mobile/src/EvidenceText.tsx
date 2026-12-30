import { ChevronDown } from "lucide-react";
import { useCallback, useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { PairedClient, Session } from "./client";
import { instance } from "./discovery";
import { artifactReference, useEvidence } from "./Evidence";
import { copyMessage } from "./ChatText";
import { Markdown, markdownPreview } from "./Markdown";
import { PortalSheets, Sheet } from "./Surface";
import { useView, type Scope } from "./Workspace";

function FullText({ scope, text, client }: { scope: Scope; text: string; client?: PairedClient }) {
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
		<article className="document"><Markdown text={text} open={visit} /></article>
		<PortalSheets.Provider value={{}}>
			{viewer}
			{link && <Sheet title="Link destination" small close={() => inspect("")}>
				<label>Address · select to copy<textarea readOnly value={link} onFocus={e => e.target.select()} /></label>
			</Sheet>}
		</PortalSheets.Provider>
	</>;
}

export function EvidenceText({ lead, client, pin, kind, text, description }: {
	lead: Session; client?: PairedClient; pin: string; kind: "review" | "response"; text: string; description: string;
}) {
	const scope = { project: lead.projectId ?? "", instance: instance(lead), form: "evidence-text", version: pin };
	const [expanded, expand] = useView(scope, kind, false);
	const { content, more } = useMemo(() => markdownPreview(text), [text]);
	const [clipped, clip] = useState(false);
	const [focused, focus] = useState(false);
	const excerpt = useRef<HTMLDivElement>(null);
	const id = useId();
	// A single paragraph may fit on the inner display but wrap on the cover.
	useLayoutEffect(() => {
		const el = excerpt.current;
		if (expanded || more || !el) return;
		const measure = () => clip(el.scrollHeight > el.clientHeight);
		measure();
		if (typeof ResizeObserver === "undefined") return;
		const observer = new ResizeObserver(measure);
		observer.observe(el);
		return () => observer.disconnect();
	}, [expanded, more, text]);
	if (!text.trim()) return null;
	// A fold can make an excerpt fit. Keep the active control until focus leaves it.
	const toggle = expanded || more || clipped || focused;
	return <div className="evidence-text" onCopy={copyMessage}>
		{!expanded && content && <div ref={excerpt} className="excerpt">{content}</div>}
		{toggle && <button className="inline-action read-evidence" aria-expanded={expanded} aria-controls={expanded ? id : undefined}
			aria-description={description} data-anchor={"read/" + pin} data-destination={pin}
			onFocus={() => focus(true)} onBlur={() => focus(false)} onClick={() => expand(expanded ? undefined : true)}>
			{expanded ? "Collapse " : "Read full "}{kind}<ChevronDown />
		</button>}
		{expanded && <div id={id} key={pin} data-anchor={"body/" + pin}><FullText {...{ scope, text, client }} /></div>}
	</div>;
}
