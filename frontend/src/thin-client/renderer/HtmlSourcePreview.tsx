import { useEffect, useState } from "react";
import { artifactContentUrl } from "../../renderer/lib/artifact-content-url";
import { HTML_SOURCE_PAGE_BYTES } from "../../renderer/lib/artifact-text";
import { Button } from "../../renderer/components/ui/button";
import { readHtmlSourcePage } from "../html-source";

/** Read-only, bounded source sections; no document execution or full-file DOM. */
export function HtmlSourcePreview({ path, rawUrl, sessionId, version, savedVersion }: { path: string; rawUrl?: string; sessionId: string; version: number | string; savedVersion?: number }) {
	const url = artifactContentUrl(sessionId, path, rawUrl, savedVersion);
	const [page, setPage] = useState(0);
	const [retry, setRetry] = useState(0);
	// A refresh changes the request, but keeps the displayed section mounted.
	const key = JSON.stringify([url, page]);
	const [result, setResult] = useState<{ key: string; content: string; binary: boolean; hasNext: boolean; error?: string }>();
	useEffect(() => {
		const controller = new AbortController();
		void (async () => {
			try {
				if (!url) throw new Error("Unable to load this section.");
				const start = page * HTML_SOURCE_PAGE_BYTES;
				const response = await fetch(url, { headers: { Range: `bytes=${start}-${start + HTML_SOURCE_PAGE_BYTES + 2}` }, signal: controller.signal, cache: "no-store" });
				if (response.status === 416 && page > 0) {
					// A rewritten report may no longer contain this section.
					await response.body?.cancel();
					if (!controller.signal.aborted) setPage(0);
					return;
				}
				const data = await readHtmlSourcePage(response, page);
				if (!controller.signal.aborted) setResult({ key, ...data });
			} catch {
				if (!controller.signal.aborted) setResult({ key, content: "", binary: false, hasNext: false, error: "Unable to load this section." });
			}
		})();
		return () => controller.abort();
	}, [url, page, key, version, retry]);
	const current = result?.key === key ? result : undefined;
	return <section aria-label="HTML source preview" className="flex min-h-0 flex-col">
		<div className="sticky top-0 z-10 flex items-center gap-3 border-b bg-background px-3 py-2 text-xs">
			<span className="flex-1">Source shown in sections · Section {page + 1} · Read-only</span>
			<Button size="xs" variant="quiet" disabled={!page || !current} onClick={() => setPage(page - 1)}>Previous section</Button>
			<Button size="xs" variant="quiet" disabled={!current?.hasNext || current.binary} onClick={() => setPage(page + 1)}>Next section</Button>
		</div>
		{!current ? <p role="status" className="p-3 text-sm">Loading source…</p>
			: current.error ? <p role="alert" className="p-3 text-sm">{current.error} <button className="underline" onClick={() => setRetry(retry + 1)}>Try again</button></p>
			: current.binary ? <p className="p-3 text-sm">Binary file preview is not available.</p>
			: <pre aria-label={path} className="whitespace-pre-wrap break-words p-3 font-mono text-xs">{current.content}</pre>}
	</section>;
}
