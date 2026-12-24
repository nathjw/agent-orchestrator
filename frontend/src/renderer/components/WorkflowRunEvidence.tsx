import { useMemo, useRef, useState } from "react";
import { diffLines } from "diff";
import { useQueryClient } from "@tanstack/react-query";
import type { components } from "../../api/schema";
import { prRepositoryFromUrl } from "../lib/pr-display";
import { plain, type Review, type Step } from "../lib/workflow-run";

type Action = components["schemas"]["WorkflowGateInput"];
const paper = "max-h-80 overflow-auto whitespace-pre-wrap break-words rounded bg-muted/40 p-2";
const button = "rounded border border-border px-2 py-1 hover:bg-accent disabled:opacity-50";

export function Documents({ step }: { step: Step }) {
	const { candidate, previous } = step;
	const changes = useMemo(
		() =>
			previous &&
			candidate &&
			diffLines(previous.content, candidate.content, { maxEditLength: 1000, timeout: 60 }),
		[previous?.content, candidate?.content],
	);
	if (!candidate)
		return previous ? (
			<div>
				<p>Previous version{plain(previous.version) && " · " + previous.version}</p>
				<pre className={paper}>{previous.content}</pre>
			</div>
		) : null;
	return (
		<div className="space-y-1">
			<p>Pinned candidate{plain(candidate.version) && " · " + candidate.version}</p>
			<pre className={paper}>{candidate.content}</pre>
			{previous && (
				<>
					<details>
						<summary>Previous version{plain(previous.version) && " · " + previous.version}</summary>
						<pre className={paper}>{previous.content}</pre>
					</details>
					{previous.content === candidate.content ? (
						<p role="alert">Unchanged from the previous version. Check the requested revisions.</p>
					) : (
						<details open>
							<summary>Changes from previous version</summary>
							<pre className={paper}>
								{changes?.map((change, i) => (
									<span
										key={i}
										className={
											change.added ? "text-success" : change.removed ? "text-error" : "text-muted-foreground"
										}
									>
										{change.value.replace(
											/^(.+)/gm,
											(line) => (change.added ? "+ " : change.removed ? "− " : "  ") + line,
										)}
										{!change.value.endsWith("\n") && "\n"}
									</span>
								)) ?? "Large change. Compare both pinned documents above."}
							</pre>
						</details>
					)}
				</>
			)}
		</div>
	);
}

function PinnedTarget({ url, head }: { url: string; head: string }) {
	const [open, setOpen] = useState(false);
	const repository = prRepositoryFromUrl(url);
	const number = url.match(/\/(?:pull|merge_requests)\/(\d+)/)?.[1];
	const target = repository && number ? repository + "#" + number : url;
	return <details onToggle={event => setOpen(event.currentTarget.open)}>
		<summary>Pinned target · {target} · {head ? "Revision " + head.slice(0, 8) : "Revision unknown"}</summary>
		{open && <><p>{url}</p>{head && <code>{head}</code>}</>}
	</details>;
}

// Use the command's pins, never a later SCM observation. Older hosts
// serialize batches as comma-separated URL and head pairs.
export function PinnedTargets({ step, review }: { step?: Step; review?: Review }) {
	const pins = new Map<string, string>();
	for (const subject of step?.subjects ?? []) {
		if (subject.pr && (subject.head || !pins.has(subject.pr))) pins.set(subject.pr, subject.head ?? "");
	}
	for (const target of step?.target?.split(", ") ?? []) {
		const [url, head] = target.trim().split(/\s+/);
		if (url && !pins.get(url)) {
			pins.set(url, head === "unknown" || head === "removed" ? "" : head?.replace(/^closed\//, "") ?? "");
		}
	}
	// Native review cards have the individual review pin, without a command.
	if (review?.pr && !pins.get(review.pr)) pins.set(review.pr, review.head);
	return [...pins].map(([url, head]) => <PinnedTarget key={url + " " + head} url={url} head={head} />);
}

export function Control({
	step,
	identity,
	disabled,
	send,
}: {
	step: Step;
	identity: string;
	disabled: boolean;
	send: (action: Pick<Action, "requestId" | "operation" | "choice" | "notes">) => Promise<void>;
}) {
	const cache = useQueryClient();
	const draftKey = ["workflow-decision", identity];
	const [notes, setNotes] = useState(() => cache.getQueryData<string>(draftKey) ?? "");
	const request = useRef({ input: "", id: "" });
	const [pending, setPending] = useState(false);
	const [error, setError] = useState("");
	const recheck = step.status === "inspection";
	async function submit(choice?: string) {
		setPending(true);
		setError("");
		const input = JSON.stringify([choice, notes]);
		if (request.current.input !== input) request.current = { input, id: crypto.randomUUID() };
		try {
			const requestId = request.current.id;
			await send(recheck ? { operation: "recheck", requestId } : { choice, notes, requestId });
			cache.removeQueries({ queryKey: draftKey, exact: true });
		} catch (e) {
			setError(e instanceof Error && plain(e.message) ? e.message : "Could not confirm request. Refresh Run.");
		} finally {
			setPending(false);
		}
	}
	return (
		<fieldset disabled={pending || disabled} className="space-y-2">
			{recheck ? (
				<>
					<p>
						Acceptance unknown. Inspect the original request and the receiver’s history. Recheck looks for a
						receipt. Only confirmed non-acceptance allows a policy retry.
					</p>
					<details>
						<summary>Original request</summary>
						<pre className={paper}>{step.request}</pre>
					</details>
					<button type="button" className={button} onClick={() => submit()}>
						Recheck receipt
					</button>
					<p className="text-muted-foreground">
						If still unknown, use Stop to prevent further work. Check the lead, review or PR before starting
						anything new. Stop cannot undo an accepted operation.
					</p>
				</>
			) : (
				<>
					<p>Decide this workflow step only. Planning acceptance is separate.</p>
					<Documents step={step} />
					{step.detail && <Evidence step={step} />}
					<label className="block">
						Notes {step.requireNotes?.length ? "required for " + step.requireNotes.join(", ") : "(optional)"}
						<textarea
							className="w-full rounded border border-border bg-background p-2"
							aria-label="Decision notes"
							value={notes}
							onChange={(e) => {
								setNotes(e.target.value);
								cache.setQueryData(draftKey, e.target.value);
							}}
						/>
					</label>
					<div className="flex flex-wrap gap-2">
						{step.choices?.map((choice) => (
							<button
								className={button}
								type="button"
								key={choice}
								disabled={step.requireNotes?.includes(choice) && !notes.trim()}
								onClick={() => submit(choice)}
							>
								{choice}
							</button>
						))}
					</div>
				</>
			)}
			{error && <p role="alert">{error}</p>}
		</fieldset>
	);
}

// Keep all gate inputs inspectable without printing serialized objects or
// using a server-supplied identifier as a document title.
function Value({ value, context }: { value: unknown; context?: "inputs" | "pin" }) {
	if (value == null) return <span>Not supplied</span>;
	if (typeof value !== "object") return <span className="whitespace-pre-wrap">{String(value)}</span>;
	if (Array.isArray(value)) return !value.length ? <span>None</span> : <ul>{value.map((item, i) => <li key={i}><Value value={item} /></li>)}</ul>;
	// Only a named input can be a daemon-resolved pin. The outer object
	// contains arbitrary names, including "content" and "version".
	if (context === "pin" && "content" in value && typeof value.content === "string" && "version" in value &&
		typeof value.version === "string" && Object.keys(value).length === 2)
		return <pre className={paper}>{value.content}</pre>;
	if (context !== "inputs" && "Kind" in value && "ID" in value && "Fields" in value &&
		typeof value.Kind === "string" && Object.keys(value).length === 3) {
		return <><span>{plain(value.Kind) ?? "Reference"}</span>{value.Fields != null && <Value value={value.Fields} />}</>;
	}
	return <dl>{Object.entries(value).map(([key, item]) =>
		<div key={key}><dt className="font-medium">{key}</dt>
			<dd className="pl-2"><Value value={item} context={context === "inputs" ? "pin" : undefined} /></dd></div>)}</dl>;
}
export function Evidence({ step }: { step: Step }) {
	if (!step.detail || step.failed || step.decision) return null;
	try {
		const data = JSON.parse(step.detail);
		if (step.status !== "gate" && typeof data?.summary === "string" && Array.isArray(data.requiredChanges) && Array.isArray(data.suggestions)) {
			return <div className="space-y-1">
				<p className="whitespace-pre-wrap">{data.summary}</p>
				{["requiredChanges", "suggestions"].map(key =>
					data[key].map((finding: Record<string, string>, i: number) => (
						<div key={key + i}>
							<p className="whitespace-pre-wrap">{key === "suggestions" ? "Suggestion" : "Required"} · {String(finding?.description ?? "")} {String(finding?.recommendation ?? "")}</p>
							{finding?.file && <details><summary>Location</summary>{String(finding.file)} {String(finding.line ?? "")}</details>}
						</div>
					)))}
			</div>;
		}
		return <Value value={data} context={step.status === "gate" ? "inputs" : undefined} />;
	} catch {
		const authored = step.kind === "agent" || step.name === "ao.present" || step.status === "gate" || !step.kind;
		return authored || plain(step.detail) ? <pre className={paper}>{step.detail}</pre> : null;
	}
}
