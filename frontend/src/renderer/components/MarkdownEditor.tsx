import { autocompletion } from "@codemirror/autocomplete";
import { defaultKeymap, history, historyKeymap, indentWithTab } from "@codemirror/commands";
import { markdown, markdownLanguage } from "@codemirror/lang-markdown";
import { yamlFrontmatter } from "@codemirror/lang-yaml";
import { HighlightStyle, indentUnit, syntaxHighlighting, defaultHighlightStyle } from "@codemirror/language";
import { tags } from "@lezer/highlight";
import { searchKeymap } from "@codemirror/search";
import { Compartment, EditorState } from "@codemirror/state";
import { drawSelection, EditorView, highlightActiveLine, keymap, lineNumbers } from "@codemirror/view";
import { Bold, Heading1, Heading2, Heading3, Heading4, Heading5, Image, Italic, Link, List, ListChecks, ListOrdered, MoreHorizontal, Pilcrow, Quote, Strikethrough } from "@/components/app-icons";
import { useCallback, useEffect, useRef } from "react";
import { Button } from "./ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from "./ui/dropdown-menu";

// CodeMirror's default URL color is fixed dark blue, even on a dark canvas.
// Theme tokens update in place when the user changes the app theme.
const linkStyle = { tag: [tags.link, tags.url], color: "var(--color-text-markdown-link)", textDecoration: "underline" };
const fileExtensions = [
	markdown(),
	syntaxHighlighting(HighlightStyle.define([
		...defaultHighlightStyle.specs,
		linkStyle,
	])),
];

// Parse the metadata separately so its closing dashes don't turn every
// field into a Setext heading. GFM matches the task lists and strikes in Preview.
const memoryExtensions = [
	yamlFrontmatter({ content: markdown({ base: markdownLanguage }) }),
	EditorView.lineWrapping,
	EditorView.theme({
		"&": { fontSize: "var(--font-size-md)" },
		".cm-scroller": { lineHeight: "var(--line-height-normal)" },
	}),
	syntaxHighlighting(HighlightStyle.define([
		{ tag: tags.heading, color: "var(--color-term-bright-blue)", fontWeight: "bold" },
		{ tag: tags.strong, fontWeight: "bold" },
		{ tag: tags.emphasis, fontStyle: "italic" },
		{ tag: tags.strikethrough, textDecoration: "line-through" },
		{ tag: tags.propertyName, color: "var(--color-term-bright-cyan)", fontWeight: "600" },
		{ tag: tags.monospace, color: "var(--color-term-bright-green)" },
		{ tag: [tags.meta, tags.contentSeparator, tags.atom, tags.labelName], color: "var(--color-term-bright-magenta)" },
		linkStyle,
	])),
];

const editorTheme = EditorView.theme({
	"&": {
		backgroundColor: "var(--color-bg-primary)",
		color: "var(--color-text-primary)",
		fontSize: "var(--font-size-sm)",
		height: "100%",
	},
	".cm-scroller": { fontFamily: "var(--font-family-mono)", overflow: "auto" },
	".cm-content": { caretColor: "var(--color-text-primary)", minHeight: "100%", padding: "1rem 1.5rem" },
	".cm-cursor, .cm-dropCursor": { borderLeftColor: "var(--color-text-primary)" },
	".cm-line": { padding: "0" },
	".cm-gutters": { backgroundColor: "var(--color-bg-secondary)", border: "0", color: "var(--color-text-muted)" },
	".cm-activeLineGutter, .cm-activeLine": { backgroundColor: "var(--color-interactive-hover)" },
	".cm-selectionBackground, ::selection": { backgroundColor: "var(--color-interactive-active) !important" },
}, { dark: false });

type MarkdownEditorProps = {
	value: string;
	onChange: (value: string) => void;
	filePath: string;
	readOnly?: boolean;
	ariaLabel?: string;
	variant?: "file" | "memory";
};

export function MarkdownEditor({ value, onChange, filePath, readOnly = false, ariaLabel, variant = "file" }: MarkdownEditorProps) {
	const editable = useRef(new Compartment());
	const containerRef = useRef<HTMLDivElement>(null);
	const viewRef = useRef<EditorView | null>(null);
	const onChangeRef = useRef(onChange);
	const userEditedRef = useRef(false);
	const applyingExternalValueRef = useRef(false);
	onChangeRef.current = onChange;

	useEffect(() => {
		if (!containerRef.current) return;
		userEditedRef.current = false;
		const lineSeparator = value.includes("\r\n") ? "\r\n" : "\n";
		const state = EditorState.create({
			doc: value,
			extensions: [
				EditorState.lineSeparator.of(lineSeparator),
				editable.current.of([EditorState.readOnly.of(readOnly), EditorView.editable.of(!readOnly)]),
				EditorView.contentAttributes.of(ariaLabel ? { "aria-label": ariaLabel } : {}),
				lineNumbers(),
				indentUnit.of("  "),
				variant === "memory" ? memoryExtensions : fileExtensions,
				history(),
				drawSelection(),
				highlightActiveLine(),
				autocompletion(),
				editorTheme,
				keymap.of([...defaultKeymap, ...historyKeymap, ...searchKeymap, indentWithTab]),
				EditorView.updateListener.of((update) => {
					if (!update.docChanged || applyingExternalValueRef.current) return;
					userEditedRef.current = true;
					onChangeRef.current(update.state.sliceDoc());
				}),
			],
		});
		const view = new EditorView({ state, parent: containerRef.current });
		viewRef.current = view;
		view.focus();
		return () => {
			view.destroy();
			viewRef.current = null;
		};
		// The editor is intentionally created once per file. React state changes
		// must not reset the user's selection or undo history.
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [filePath, variant]);

	useEffect(() => {
		viewRef.current?.dispatch({ effects: editable.current.reconfigure([EditorState.readOnly.of(readOnly), EditorView.editable.of(!readOnly)]) });
	}, [readOnly]);

	useEffect(() => {
		const view = viewRef.current;
		if (!view || userEditedRef.current || view.state.sliceDoc() === value) return;
		applyingExternalValueRef.current = true;
		view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: value } });
		applyingExternalValueRef.current = false;
	}, [value]);

	const dispatchText = useCallback((insert: string, from: number, to: number, selection?: { anchor: number; head: number }) => {
		const view = viewRef.current;
		if (!view || view.state.facet(EditorState.readOnly)) return;
		view.dispatch({ changes: { from, to, insert }, selection });
		view.focus();
	}, []);
	const wrapSelection = useCallback((before: string, after: string) => {
		const view = viewRef.current;
		if (!view) return;
		const { from, to } = view.state.selection.main;
		const selected = view.state.sliceDoc(from, to);
		dispatchText(`${before}${selected}${after}`, from, to, { anchor: from + before.length, head: to + before.length });
	}, [dispatchText]);
	const setBlockPrefix = useCallback((prefix: string) => {
		const view = viewRef.current;
		if (!view) return;
		const selection = view.state.selection.main;
		const line = view.state.doc.lineAt(selection.from);
		const content = line.text.replace(/^(?:#{1,6}\s+|[-*+]\s+(?:\[[ xX]\]\s+)?|\d+[.)]\s+|>\s?)/, "");
		const next = prefix ? `${prefix}${content}` : content;
		dispatchText(next, line.from, line.to, { anchor: line.from + Math.min(selection.anchor - line.from, next.length), head: line.from + Math.min(selection.head - line.from, next.length) });
	}, [dispatchText]);
	const insertLink = useCallback(() => {
		const view = viewRef.current;
		if (!view) return;
		const { from, to } = view.state.selection.main;
		const selected = view.state.sliceDoc(from, to) || "link text";
		const text = `[${selected}](url)`;
		const urlStart = from + selected.length + 3;
		dispatchText(text, from, to, { anchor: urlStart, head: urlStart + 3 });
	}, [dispatchText]);
	const insertImage = useCallback(() => {
		const view = viewRef.current;
		if (!view) return;
		const { from, to } = view.state.selection.main;
		const text = "![alt text](image-url)";
		dispatchText(text, from, to, { anchor: from + 2, head: from + 10 });
	}, [dispatchText]);
	const action = (label: string, icon: React.ReactNode, onClick: () => void) => (
		<Button disabled={readOnly} aria-label={label} onMouseDown={(event) => event.preventDefault()} onClick={onClick} size="icon-sm" type="button" variant="quiet">{icon}</Button>
	);
	return (
		<div className="flex h-full min-h-0 flex-col">
			<div aria-label="Markdown formatting" className="flex min-h-9 shrink-0 items-center gap-0.5 overflow-x-auto border-b border-border bg-background px-2 py-1" role="toolbar">
				{action("Paragraph", <Pilcrow />, () => setBlockPrefix(""))}
				{action(`Heading ${1}`, <Heading1 />, () => setBlockPrefix("# "))}
				{action(`Heading ${2}`, <Heading2 />, () => setBlockPrefix("## "))}
				{action(`Heading ${3}`, <Heading3 />, () => setBlockPrefix("### "))}
				<span aria-hidden="true" className="mx-1 h-5 w-px bg-border" />
				{action("Bold", <Bold />, () => wrapSelection("**", "**"))}
				{action("Italic", <Italic />, () => wrapSelection("*", "*"))}
				{action("Strikethrough", <Strikethrough />, () => wrapSelection("~~", "~~"))}
				<span aria-hidden="true" className="mx-1 h-5 w-px bg-border" />
				{action("Bulleted list", <List />, () => setBlockPrefix("- "))}
				{action("Numbered list", <ListOrdered />, () => setBlockPrefix("1. "))}
				{action("Task list", <ListChecks />, () => setBlockPrefix("- [ ] "))}
				{action("Block quote", <Quote />, () => setBlockPrefix("> "))}
				{action("Insert link", <Link />, insertLink)}
				{action("Insert image", <Image />, insertImage)}
				<DropdownMenu>
					<DropdownMenuTrigger asChild>{action("More Markdown formatting", <MoreHorizontal />, () => undefined)}</DropdownMenuTrigger>
					<DropdownMenuContent align="end" className="w-48">
						<DropdownMenuLabel>Headings</DropdownMenuLabel>
						<DropdownMenuItem onSelect={() => setBlockPrefix("#### ")}><Heading4 /> {`Heading ${4}`}</DropdownMenuItem>
						<DropdownMenuItem onSelect={() => setBlockPrefix("##### ")}><Heading5 /> {`Heading ${5}`}</DropdownMenuItem>
						<DropdownMenuSeparator />
						<DropdownMenuItem onSelect={() => setBlockPrefix("")}><Pilcrow /> Paragraph</DropdownMenuItem>
					</DropdownMenuContent>
				</DropdownMenu>
			</div>
			<div aria-label={ariaLabel ? undefined : `Edit ${filePath}`} className="min-h-0 flex-1 overflow-hidden" ref={containerRef} role={ariaLabel ? undefined : "textbox"} />
		</div>
	);
}
