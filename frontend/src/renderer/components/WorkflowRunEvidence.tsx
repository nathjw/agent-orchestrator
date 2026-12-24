import { useMemo, useRef, useState } from "react";
import { diffLines } from "diff";
import { useQueryClient } from "@tanstack/react-query";
import type { components } from "../../api/schema";
import { plain, type Step } from "../lib/workflow-run";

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
function Value({ value }: { value: unknown }) {
	if (value == null) return null;
	if (typeof value !== "object") return <span>{plain(String(value)) ?? "See Diagnostics"}</span>;
	if ("content" in value && typeof value.content === "string") return <pre className={paper}>{value.content}</pre>;
	return <dl>{Object.entries(value).filter(([, v]) => v != null).map(([key, item]) =>
		<div key={key}><dt className="font-medium">{plain(key) ?? "Input"}</dt>
			<dd className="pl-2"><Value value={item} /></dd></div>)}</dl>;
}
export function Evidence({ step }: { step: Step }) {
	if (!step.detail || step.failed || step.decision) return null;
	try {
		const data = JSON.parse(step.detail);
		if (typeof data?.summary === "string" && Array.isArray(data.requiredChanges) && Array.isArray(data.suggestions)) {
			return <div className="space-y-1">
				<p>{plain(data.summary)}</p>
				{["requiredChanges", "suggestions"].map(key =>
					data[key].map((finding: Record<string, string>, i: number) => (
						<div key={key + i}>
							<p>{key === "suggestions" ? "Suggestion" : "Required"} · {plain(finding?.description) ?? "See Diagnostics"} {plain(finding?.recommendation)}</p>
							<details><summary>Location</summary>{String(finding?.file)} {String(finding?.line ?? "")}</details>
						</div>
					)))}
			</div>;
		}
		return <Value value={data} />;
	} catch {
		return plain(step.detail) ? <pre className={paper}>{step.detail}</pre> : null;
	}
}
