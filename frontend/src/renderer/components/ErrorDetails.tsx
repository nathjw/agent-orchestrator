
export function ErrorDetails({ details }: { details?: string }) {
	return details ? <details className="mt-2 min-w-0 text-xs">
		<summary className="cursor-pointer font-medium">Error details</summary>
		<pre className="mt-2 max-h-64 select-text overflow-auto whitespace-pre-wrap break-words rounded-md border border-border bg-background/70 p-2 font-mono text-[11px]">{details}</pre>
	</details> : null;
}
