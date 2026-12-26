import { money } from "./chat/ChatCosts";
import { clientForSessionHost } from "../lib/host-clients";
import { useId, useMemo, useState } from "react";
import { diffLines } from "diff";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { components } from "../../api/schema";
import { recovery } from "../lib/workflow-status";
import { targets } from "../lib/workflow-activity";
import { AppLink } from "./AppLink";
import { citationUrl } from "../lib/external-link-policy";
import { aoBridge } from "../lib/bridge";
import { prRepositoryFromUrl } from "../lib/pr-display";
import { plain, type Review, type Step } from "../lib/workflow-run";

type Action = components["schemas"]["WorkflowGateInput"];
const paper = "max-h-80 overflow-auto whitespace-pre-wrap break-words rounded bg-muted/40 p-2";
const button = "rounded border border-border px-2 py-1 hover:bg-accent disabled:opacity-50";
function focusError(node: HTMLParagraphElement | null) {
	node?.focus();
}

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
			<p>Draft for this decision{plain(candidate.version) && " · " + candidate.version}</p>
			<pre className={paper}>{candidate.content}</pre>
			<details><summary>File versions</summary><p>Current · <code>{candidate.version}</code></p>
				{previous && <p>Previous · <code>{previous.version}</code></p>}</details>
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
	const pins = step ? targets(step) : new Map<string, string>();
	// Native review cards have the individual review pin, without a command.
	if (review?.pr && !pins.get(review.pr)) pins.set(review.pr, review.head);
	return [...pins].map(([url, head]) => <PinnedTarget key={url + " " + head} url={url} head={head} />);
}

export function CopyText({ text, label }: { text: string; label: string }) {
	const [message, setMessage] = useState("");
	return <><button type="button" className="wr-link" onClick={async () => {
		try {
			await aoBridge.clipboard.writeText(text);
			setMessage("Copied");
		} catch { setMessage("Select the text to copy it manually."); }
	}}>Copy {label}</button> <span role="status">{message}</span></>;
}

type Request = Pick<Action, "requestId" | "operation" | "choice" | "notes">;

export function consequence(step: Step, choice: string) {
	const loop = step.draft;
	const round = step.location?.round;
	if (!loop || !round || round > loop.limit) return "Records this answer. The next step depends on the workflow.";
	if (choice === loop.stops) return loop.rejection ? "Stops the run. " + loop.rejection : "Stops the run.";
	if (choice === loop.returns) {
		if (loop.continuation === "implement") return "Passes this file to the lead for implementation.";
		if (loop.continuation === "present") return "Returns this file for Planning acceptance. Coding won’t start.";
		return "Returns this file to the calling workflow.";
	}
	if (round === loop.limit) return "Ends the run. There is no further draft." + (loop.exhaustion ? " " + loop.exhaustion : "");
	return "Sends this draft and your notes to the writer for draft " + (round + 1) + ".";
}

export function Control({
	step,
	identity,
	disabled,
	explained,
	send,
}: {
	step: Step;
	identity: string;
	disabled: boolean;
	explained: boolean;
	send: (action: Request) => Promise<void>;
}) {
	const cache = useQueryClient();
	const draftKey = ["workflow-decision", identity];
	const [notes, setNotes] = useState(() => cache.getQueryData<string>(draftKey) ?? "");
	const requestKey = ["workflow-request", identity];
	const [pending, setPending] = useState(false);
	const [error, setError] = useState("");
	const [selection, select] = useState<string>();
	const group = useId();
	const lookup = recovery(step);
	const recheck = step.status === "inspection";
	const tooLong = new TextEncoder().encode(notes).length > 16384;
	async function submit(choice?: string) {
		if ((!recheck && (!choice || !step.choices?.includes(choice))) || disabled || pending || tooLong || (choice && step.requireNotes?.includes(choice) && !notes.trim())) return;
		const last = cache.getQueryData<{ action: Request; pending: boolean }>(requestKey);
		if (last?.pending) return;
		const same = last && last.action.choice === choice && (recheck || last.action.notes === notes);
		const action: Request = same ? last.action : recheck ? { operation: "recheck", requestId: crypto.randomUUID() } :
			{ choice, notes, requestId: crypto.randomUUID() };
		cache.setQueryData(requestKey, { action, pending: true });
		setPending(true);
		setError("");
		try {
			await send(action);
			cache.removeQueries({ queryKey: draftKey, exact: true });
		} catch {
			setError("Could not confirm the request. Check the refreshed status before continuing.");
		} finally {
			cache.setQueryData(requestKey, { action, pending: false });
			setPending(false);
		}
	}
	return (
		<fieldset disabled={pending || disabled} className="space-y-2">
			{recheck ? (
				<>
					{!explained && <p>{lookup.reason} {lookup.next}</p>}
					<details>
						<summary>Original request</summary>
						{step.request ? <><CopyText text={step.request} label="request" />
							<pre tabIndex={0} className={paper}>{step.request}</pre></> : <p>Request details unavailable.</p>}
					</details>
					<button type="button" className={button} onClick={event => { if (event.detail < 2) void submit(); }}>
						{lookup.action}
					</button>
					<p className="text-muted-foreground">
						Stop prevents further work. It cannot undo an accepted request.
					</p>
				</>
			) : (
				<>
					<p>Your choice applies only to this version.</p>
					<Documents step={step} />
					{step.detail && <Evidence step={step} />}
					<div>
						{step.choices?.map((choice, i) => (
							<button type="button" key={choice} aria-label={choice} aria-pressed={selection === choice}
								aria-describedby={group + i} className="wr-choice"
								disabled={(step.requireNotes?.includes(choice) && !notes.trim()) || tooLong}
								onClick={() => select(choice)}>
								<strong>{choice}</strong>
								<span id={group + i}>{consequence(step, choice)} {step.requireNotes?.includes(choice) && "Notes required."}</span>
							</button>
						))}
					</div>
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
					<button className={button + " wr-action"} type="button"
						disabled={!selection || (step.requireNotes?.includes(selection) && !notes.trim()) || tooLong}
						onClick={event => { if (event.detail < 2) void submit(selection); }}>
						{selection ? "Confirm “" + selection + "”" : "Choose an answer"}
					</button>
				</>
			)}
			{tooLong && <p role="alert">Shorten the notes to 16 KiB or less.</p>}
			{pending && <p role="status">Checking the latest run…</p>}
			{error && <p role="alert" tabIndex={-1} ref={focusError}>{error}</p>}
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
function citation(text: string) {
	const href = citationUrl(text);
	return href ? <AppLink href={href} systemBrowser noHoverPreview className="underline">{href}</AppLink> : text;
}

export function Evidence({ step }: { step: Step }) {
	if (!step.detail || step.failed || step.decision) return null;
	try {
		const data = JSON.parse(step.detail);
		if (step.kind === "agent" && Array.isArray(data?.findings) && Array.isArray(data.gaps) &&
			Object.keys(data).length === 2 && data.gaps.every((g: unknown) => typeof g === "string") &&
			data.findings.every((f: Record<string, unknown>) => f && Object.keys(f).length === 6 &&
				["statement", "stance", "kind", "title", "reference", "locator"].every(k => typeof f[k] === "string"))) {
			return <div className="space-y-2 whitespace-pre-wrap [overflow-wrap:anywhere]">
				{data.findings.length ? <p>Agent citations · Check the sources before accepting.</p> : <p>No supported findings</p>}
				{data.findings.map((f: Record<string, string>, i: number) => <div key={i}>
					<p><strong>{f.stance}</strong> · {f.statement}</p>
					<p>{f.title} · {f.locator}</p>
					<p>{f.kind} · {f.kind === "web" ? citation(f.reference) : f.reference}</p>
				</div>)}
				{data.gaps.map((gap: string, i: number) => <p key={i}>Gap · {gap}</p>)}
			</div>;
		}
		if (step.status !== "gate" && typeof data?.summary === "string" && Array.isArray(data.requiredChanges) && Array.isArray(data.suggestions)) {
			return <div className="space-y-1">
				<p className="whitespace-pre-wrap">{data.summary}</p>
				{["requiredChanges", "suggestions"].map(key =>
					data[key].map((finding: Record<string, string>, i: number) => (
						<div key={key + i}>
							<p className="whitespace-pre-wrap">{key === "suggestions" ? "Suggestion" : "Required"} · {String(finding?.description ?? "")}</p>
							{finding?.recommendation && <p className="whitespace-pre-wrap">Recommendation · {String(finding.recommendation)}</p>}
							{finding?.file && <details><summary>Location</summary>{String(finding.file)} {String(finding.line ?? "")}</details>}
						</div>
					)))}
			</div>;
		}
		return <Value value={data} context={step.status === "gate" ? "inputs" : undefined} />;
	} catch {
		const authored = step.kind === "agent" || step.name === "ao.present" || step.status === "gate" || !step.kind;
		return authored ? <pre className={paper}>{step.detail}</pre> : null;
	}
}

// A task agent can now have many assignments. Only an attributed turn
// estimate belongs here, never the cumulative conversation total.
export function TurnCost({ hostId, sessionId, turnId, settled }: {
	hostId?: string; sessionId: string; turnId: string; settled: boolean;
}) {
	const { data } = useQuery({
		// An unknown receipt can already have a timestamp. Refresh partial costs only on settlement.
		queryKey: ["workflow-turn-costs", hostId, sessionId, turnId, settled],
		retry: false,
		queryFn: async ({ signal }) => {
			const response = await clientForSessionHost(hostId).GET("/api/v1/sessions/{sessionId}/chat-costs", {
				params: { path: { sessionId } }, signal,
			});
			return response.data?.turns ?? [];
		},
	});
	const cost = data?.find(turn => turn.turnId === turnId);
	return cost ? <p>Turn estimate · {money(cost.amount)}</p> : null;
}
