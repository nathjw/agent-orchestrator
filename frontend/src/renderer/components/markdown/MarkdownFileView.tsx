import type { FilesSource } from "../../hooks/useSessionWorkspaceFiles";
/**
 * Shared rendered view for Markdown files, including artifact thumbnails,
 * expanded previews, and the sidebar's file viewer.
 *
 * Also shown alongside a Markdown file's diff. The Markdown structure uses
 * github-markdown-css with AO theme tokens shared across every
 * file surface.
 *
 * Two choices carried over from `ChatMarkdown.tsx`, for the same reasons:
 *
 *   - `rehype-raw` is deliberately absent. A worker's markdown file is agent-
 *     produced content; markdown-only is the whole sanitization story and there
 *     is no schema to get wrong — except ```mermaid fences, which render as
 *     diagrams through the shared `MermaidBlock` (strict mode plus DOMPurify,
 *     active-content tags forbidden), and formulas, which the shared
 *     `MathFormula` typesets with KaTeX's `trust: false`, matching the chat surface.
 *   - Fenced code reuses the app's Shiki engine (`lib/code-highlight.ts`).
 *     Its JavaScript regex engine needs no WASM or CSP exception, and its
 *     syntax classes use AO's existing palette in both themes.
 *
 * Document colors follow AO's active CSS tokens, including custom themes,
 * rather than the operating system's preferred color scheme.
 */

import Markdown, { type Components } from "react-markdown";
import type { PluggableList } from "unified";
import remarkGfm from "remark-gfm";
import { rehypeGithubAlerts } from "rehype-github-alerts";
import rehypeSlug from "rehype-slug";
import rehypeAutolinkHeadings from "rehype-autolink-headings";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useMarkdownFontsReady } from "../../hooks/useMarkdownFontsReady";
import { canonicalLanguage } from "../../lib/code-highlight";
import { fenceOf } from "../../lib/markdown-fence";
import { isAbsoluteMarkdownAssetSrc } from "../../lib/markdown-image-resolver";
import { citationUrl, isWebLink } from "../../lib/external-link-policy";
import { isInlineMath, remarkMath } from "../../lib/remark-math";
import { stripMarkdownFrontmatter } from "../../lib/markdown-frontmatter";
import { useUiStore } from "../../stores/ui-store";
import { cn } from "../../lib/utils";
import { CopyButton } from "../chat/CopyButton";
import { HighlightedCode } from "../chat/HighlightedCode";
import { MermaidBlock } from "../chat/MermaidBlock";
import { MathFormula } from "../chat/MathFormula";
import "../chat/code-theme.css";
import "github-markdown-css/github-markdown.css";
import "./markdown-file.css";
import { MarkdownFileContext } from "./markdown-file-context";
import { MarkdownImage } from "./MarkdownImage";
import { MarkdownExternalLink } from "./MarkdownExternalLink";

import { rehypeExcerptSource, excerptElementProps } from "../../lib/rehype-excerpt-source";
import { useHasChatComposer } from "../../lib/chat-context-bus";
import { sessionUiKey } from "../../lib/hosts";
import { MarkdownSelectionActions, type MarkdownReferenceIdentity } from "./MarkdownSelectionActions";

const REMARK_PLUGINS = [remarkGfm];
const MATH_REMARK_PLUGINS = [remarkGfm, remarkMath];

// rehype-slug must run before rehype-autolink-headings, which reads the `id`
// the former just attached. The anchor mirrors GitHub's own markup exactly
// (`.anchor` > `.octicon.octicon-link`) so github-markdown-css's own hover-
// reveal CSS applies with no extra styling of our own.
const REHYPE_PLUGINS: PluggableList = [
	[rehypeGithubAlerts, {}],
	rehypeSlug,
	[
		rehypeAutolinkHeadings,
		{
			properties: { className: ["anchor"], ariaHidden: true, tabIndex: -1 },
			content: { type: "element", tagName: "span", properties: { className: ["octicon", "octicon-link"] }, children: [] },
		},
	],
];

type MarkdownFileViewProps = {
	annotationIdentity?: MarkdownReferenceIdentity;
	sessionId: string;
	hostId?: string;
	filePath: string;
	content: string;
	/** The daemon capped the file it sent; what renders below is a prefix of it. */
	truncated: boolean;
	/** The file detail's load timestamp, for cache-busting relative images. */
	version: number;
	/** Saved artifacts may have no asset root. They still use artifact link and image rules. */
	artifact?: { origin?: string };
	snapshotSource?: Extract<FilesSource,{kind:"snapshot"}>;
	/** Thumbnails share document styling without nested links or controls. */
	presentation?: "document" | "thumbnail";
};

export function MarkdownFileView(props: MarkdownFileViewProps) {
	// A navigation changes the document; background content/fingerprint updates do not.
	const identity = JSON.stringify([props.sessionId, props.hostId, props.filePath, props.artifact,
		props.snapshotSource, props.annotationIdentity?.source?.kind, props.annotationIdentity?.source?.number,
		props.annotationIdentity?.commitSha]);
	return <MarkdownFileDocument key={identity} {...props} />;
}

function MarkdownFileDocument({
	sessionId,
	hostId,
	filePath,
	content: incomingContent,
	truncated,
	version: incomingVersion,
	artifact,
	snapshotSource,
	presentation = "document",
	annotationIdentity: incomingIdentity,
}: MarkdownFileViewProps) {
	const [annotationActive, setAnnotationActive] = useState(false);
	const displayed = useRef({ content: incomingContent, version: incomingVersion, annotationIdentity: incomingIdentity });
	// Keep the DOM range and its captured revision together while a comment is open,
	// even when an already-running workspace query returns newer file contents.
	if (!annotationActive) displayed.current = { content: incomingContent, version: incomingVersion, annotationIdentity: incomingIdentity };
	const { content, version, annotationIdentity } = displayed.current;
	const fontsReady = useMarkdownFontsReady();
	const isArtifact = !!artifact;
	const artifactOrigin = artifact?.origin;
	const thumbnail = presentation === "thumbnail";
	const hasComposer = useHasChatComposer(sessionUiKey(sessionId, hostId));
	const canAnnotate = Boolean(annotationIdentity && hasComposer && !thumbnail);
	useEffect(() => { if (!canAnnotate) setAnnotationActive(false); }, [canAnnotate]);
	const body = stripMarkdownFrontmatter(content);
	const sourceOffset = content.length - body.length;
	const plugins = useMemo<PluggableList>(() => [...REHYPE_PLUGINS, [rehypeExcerptSource, { offset: sourceOffset }]], [sourceOffset]);
	const bodyRef = useRef<HTMLDivElement>(null);
	const renderMath = useUiStore((state) => state.renderMath);
	const contextValue = useMemo(() => ({ sessionId, hostId, filePath, version, artifactOrigin, snapshotSource }), [sessionId, hostId, filePath, version, artifactOrigin,snapshotSource]);

	// Heading slugs are unique per rendered file, not per document, and the Files
	// tab expands many files at once — two open READMEs both containing
	// "## Overview" put two `id="overview"` in the same DOM. Resolving inside this
	// file's own container is what keeps a fragment link on the file it was
	// written in; `document.getElementById` would hand back whichever came first.
	// It also leaves a hand-written `[x](#overview)` working, which prefixing the
	// slugs would have broken.
	const onFragmentClick = useCallback((fragment: string) => {
		const id = fragment.slice(1);
		if (!id) return;
		bodyRef.current
			?.querySelector(`[id="${CSS.escape(id)}"]`)
			?.scrollIntoView({ behavior: "smooth", block: "start" });
	}, []);

	const components = useMemo<Components>(
		() => ({
			pre: ({ children, node }) => {
				const fence = fenceOf(children);
				if (!fence) return <>{children}</>;
				// Diagrams render through the same sandboxed SVG path as chat;
				// a markdown preview that showed source where chat showed a
				// picture would disagree with the conversation about the file.
				if (fence.language?.toLowerCase() === "mermaid") {
					return <div {...excerptElementProps(node)} data-excerpt-block=""><MermaidBlock code={fence.code} interactive={!thumbnail} /></div>;
				}
				if (fence.language?.toLowerCase() === "math") return <div {...excerptElementProps(node)} data-excerpt-block=""><MathFormula tex={fence.code} display /></div>;
				return (
					<div className="group/md-code relative" {...excerptElementProps(node)} data-excerpt-block="">
						<pre className="markdown-code">
							<code>
								<HighlightedCode code={fence.code} language={canonicalLanguage(fence.language)} />
							</code>
						</pre>
						{/* Hover-revealed, and focus-revealed so the keyboard can reach it. */}
						{thumbnail ? null : <CopyButton
							compact
							className="absolute right-2 top-2 bg-background opacity-0 transition-opacity focus-visible:opacity-100 group-hover/md-code:opacity-100"
							label="Copy code"
							text={fence.code}
						/>}
					</div>
				);
			},

			code: ({ node: _node, className, children, ...rest }) =>
				isInlineMath(className) ? (
					<span {...excerptElementProps(_node)} data-excerpt-block=""><MathFormula tex={String(children ?? "")} /></span>
				) : (
					<code className={className} {...rest}>
						{children}
					</code>
				),

			// Without an artifact root a relative path must not fall back to the workspace.
			img: ({ src, alt }) => {
				const url = typeof src === "string" ? src : undefined;
				if (isArtifact && !url?.startsWith("data:") && (!artifactOrigin || !url || isAbsoluteMarkdownAssetSrc(url.trim()))) {
					return <span>{alt}</span>;
				}
				return <MarkdownImage src={url} alt={alt} interactive={!thumbnail} />;
			},

			// A dispatcher, not a single link renderer: a same-page heading fragment
			// scrolls to that heading; a genuine http(s)/mailto link opens
			// externally; a relative link to another repo file (`./OTHER.md`) has no
			// in-app navigation target today, so it renders as inert text rather than
			// a link that would silently do nothing (or worse, navigate the app
			// shell).
			a: ({ href, children, node, ...rest }) => {
				if (thumbnail) return <span>{children}</span>;
				// Linked pictures open in the image viewer too. Avoid placing the
				// image's zoom button inside an external or fragment link.
				if (node?.children.some(function containsImage(child): boolean {
					return child.type === "element" && (child.tagName === "img" || child.children.some(containsImage));
				})) return <span>{children}</span>;
				if (!href) return <>{children}</>;
				if (href.startsWith("#")) {
					return (
						<a
							href={href}
							{...rest}
							onClick={(event) => {
								event.preventDefault();
								onFragmentClick(href);
							}}
						>
							{children}
						</a>
					);
				}
				if (isArtifact && isWebLink(href)) {
					const url = citationUrl(href);
					return <span {...excerptElementProps(node)}>{url ? <MarkdownExternalLink href={url} noHoverPreview>{children}</MarkdownExternalLink> : children}</span>;
				}
				if (isWebLink(href) || href.startsWith("mailto:")) {
					return <span {...excerptElementProps(node)}><MarkdownExternalLink href={href}>{children}</MarkdownExternalLink></span>;
				}
				return <span {...excerptElementProps(node)}>{children}</span>;
			},
		}),
		[onFragmentClick, thumbnail, isArtifact, artifactOrigin],
	);
	return (
		<MarkdownFileContext.Provider value={contextValue}>
			<div className={cn("ao-document-surface relative min-h-full select-text", thumbnail && "h-full")} inert={thumbnail || undefined}>
				{truncated && !thumbnail ? (
					<div className="shrink-0 border-b border-border bg-warning/10 px-3 py-1.5 text-xs text-warning">
						Rendered preview truncated.
					</div>
				) : null}
				{/* github-markdown-css hangs each heading's `.anchor` link icon 20px
				    into the left gutter (`margin-left: -20px`), so the inline padding
				    must be wider than that or the scroll container clips the icon. */}
				<div className={cn("markdown-body ao-markdown", thumbnail && "min-h-full")} ref={bodyRef} data-markdown-annotations={canAnnotate ? "" : undefined} style={{ visibility: fontsReady ? "visible" : "hidden" }}>
					<Markdown remarkPlugins={renderMath ? MATH_REMARK_PLUGINS : REMARK_PLUGINS} rehypePlugins={plugins} components={components}>
						{thumbnail ? body.slice(0, 4000) : body}
					</Markdown>
				</div>
				{annotationIdentity && canAnnotate ? <MarkdownSelectionActions onActiveChange={setAnnotationActive} bodyRef={bodyRef} content={content} filePath={filePath} sessionId={sessionId} hostId={hostId} identity={annotationIdentity} /> : null}
			</div>
		</MarkdownFileContext.Provider>
	);
}
