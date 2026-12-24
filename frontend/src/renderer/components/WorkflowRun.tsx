import { useSelectedAgent, useArchivedAgents } from "../lib/task-agent-selection";
import { sessionUiKey } from "../lib/hosts";
import { useMemo, useRef, useState } from "react";
import { diffLines } from "diff";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { clientForSessionHost } from "../lib/host-clients";
import { apiErrorException } from "../lib/api-error-exception";
import type { components } from "../../api/schema";

type Group = components["schemas"]["WorkflowRunGroup"];
type Step = components["schemas"]["WorkflowStepView"];
type Action = components["schemas"]["WorkflowGateInput"];
const paper = "max-h-80 overflow-auto whitespace-pre-wrap break-words rounded bg-muted/40 p-2";
const button = "rounded border border-border px-2 py-1 hover:bg-accent disabled:opacity-50";

function Documents({ step }: { step: Step }) {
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
				<p>Previous version · {previous.version}</p>
				<pre className={paper}>{previous.content}</pre>
			</div>
		) : null;
	return (
		<div className="space-y-1">
			<p>Pinned candidate · {candidate.version}</p>
			<pre className={paper}>{candidate.content}</pre>
			{previous && (
				<>
					<details>
						<summary>Previous version · {previous.version}</summary>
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

function Control({
	step,
	identity,
	send,
}: {
	step: Step;
	identity: string;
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
			setError(e instanceof Error ? e.message : "Could not confirm request. Refresh Run.");
		} finally {
			setPending(false);
		}
	}
	return (
		<fieldset disabled={pending} className="space-y-2">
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
					{step.detail && <pre className={paper}>{step.detail}</pre>}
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

const waits: Record<string, string> = {
	"awaiting ao.taskCompleted": "Waiting for task completion",
	"awaiting ao.planAccepted": "Waiting for Planning acceptance",
	requires_fresh_settlement: "Waiting for updated settlement evidence",
	resource_busy: "Waiting for another operation to finish",
};
const labels: Record<string, string> = {
	"task.lead": "Lead assignment",
	"ao.requestNativeReview": "Native review",
	"ao.reserveReview": "Reserve review",
	"ao.submitReview": "Publish review",
	"ao.present": "Present for Planning acceptance",
	"ao.merge": "Merge",
	"ao.requestCompletion": "Request completion",
	"ao.sendCI": "Send CI failure",
	"ao.sendConflict": "Send conflict",
	"ao.sendFeedback": "Send feedback",
	"ao.notifySupervisor": "Notify supervisor",
};
function target(value?: string) {
	return value?.replace(/https?:\/\/[^\s,]+\/pull\/(\d+) ([^\s,]+)/g, "PR $1 at head $2");
}
function Report({ detail }: { detail: string }) {
	try {
		const data = JSON.parse(detail);
		if (
			typeof data?.summary === "string" &&
			Array.isArray(data.requiredChanges) &&
			Array.isArray(data.suggestions)
		)
			return (
				<div className="space-y-1">
					<p>{data.summary}</p>
					{["requiredChanges", "suggestions"].map((key) =>
						data[key].map((finding: Record<string, string>, i: number) => (
							<p key={key + i}>
								{key === "suggestions" ? "Suggestion" : "Required"} · {String(finding.file)}{" "}
								{String(finding.line ?? "")} · {String(finding.description)} {String(finding.recommendation)}
							</p>
						)),
					)}
					<details>
						<summary>Raw report</summary>
						<pre className={paper}>{detail}</pre>
					</details>
				</div>
			);
	} catch {
		/* Pinned document or plain diagnostic. */
	}
	return <pre className={paper}>{detail}</pre>;
}
function Progress({ step, steps, group }: { step: Step; steps: Step[]; group?: Group }) {
	const members = group?.members ?? step.location!.members!;
	const latest = new Map(steps.map((s) => [s.location?.branch, s]));
	// A bounded command window can omit validated branches. Older hosts
	// only provide the step receipts.
	const completed = new Set(group ? group.completed : members.filter((m) => latest.get(m)?.received));
	const waiting = group ? (group.outstanding ?? []) : members.filter((m) => !completed.has(m));
	const retired = group
		? group.superseded
		: waiting.length > 0 && waiting.every((m) => ["retired", "superseded"].includes(latest.get(m)?.status ?? ""));
	return (
		<div className="space-y-1 rounded border border-border p-2">
			<p className="font-medium">
				{completed.size} of {members.length} reports received
				{retired ? " · superseded" : waiting.length ? ", waiting for " + waiting.join(", ") : ""}
				{step.target ? " on " + target(step.target) : ""}
			</p>
			<ol>
				{members.map((m) => {
					const s = latest.get(m);
					const missing = retired ? "superseded" : waiting.includes(m) ? "pending" : "unknown";
					return (
						<li key={m}>
							{m} · {completed.has(m) ? "received" : s?.failed ? "failed" : (s?.status ?? missing)}
							{s && " · attempt " + s.attempt}
						</li>
					);
				})}
			</ol>
		</div>
	);
}

export function WorkflowRun({
	hostId,
	id,
	reason,
	nextAction,
}: {
	hostId?: string;
	id: string;
	reason?: string;
	nextAction?: string;
}) {
	const key = sessionUiKey(id, hostId);
	const [, selectAgent] = useSelectedAgent(key);
	const [, showArchived] = useArchivedAgents(key);
	const cache = useQueryClient();
	const queryKey = ["workflow-run", hostId, id];
	const params = { path: { sessionId: id } };
	const query = useQuery({
		queryKey,
		retry: false,
		refetchInterval: 5000,
		queryFn: async () => {
			const previous = cache.getQueryData<components["schemas"]["WorkflowInspection"]>(queryKey);
			const knownSnapshot = previous?.topology ? previous.snapshot : undefined;
			const { data, error } = await clientForSessionHost(hostId).GET(
				"/api/v1/sessions/{sessionId}/workflow/run",
				{ params: knownSnapshot ? { ...params, query: { knownSnapshot } } : params },
			);
			if (error) throw apiErrorException(error);
			if (data.graphAvailable && !data.topology && knownSnapshot && data.snapshot === knownSnapshot) {
				return { ...data, topology: previous?.topology };
			}
			return data;
		},
	});
	const run = query.data;
	if (!run) return <p>{query.isError ? "Run unavailable. Check the session host and reconnect." : reason}</p>;
	const results = new Map(run.groups?.map((g) => [g.id, g]));
	const groups = new Map<string, Step[]>();
	for (const s of run.steps) {
		const group = s.location?.group;
		if (group) {
			if (!groups.has(group)) groups.set(group, []);
			groups.get(group)!.push(s);
		}
	}
	const active =
		run.steps.find((s) => s.status === "inspection") ?? run.steps.find((s) => s.status === "gate");
	const busy = run.steps.some((s) => ["claimed", "checking", "pending", "dispatching", "running"].includes(s.status));
	const waiting = run.waits?.map((w) => waits[w] ?? w.replaceAll("_", " ")).join(" · ");
	return (
		<section className="space-y-2 break-words">
			<h4>Run · {run.outcome === "success" ? "Settled" : run.outcome || "Active"}</h4>
			{run.workflowRef && (
				<details>
					<summary>
						<span>{run.workflowRef}</span> · Run revision {run.revision}
					</summary>
					{run.selection?.map((setting, index) => <p key={index}>{setting}</p>)}
				</details>
			)}
			{run.outcome === "exhausted" && (
				<p>Revision limit reached. Review the last draft before starting a new task.</p>
			)}
			{run.outcome === "rejected" && <p>Rejected. Review the decision notes before starting new work.</p>}
			{query.isError && <p role="alert">Showing the last known state. Reconnect to refresh.</p>}
			{run.milestones?.map((m, i) => (
				<p key={i}>
					{m === "ready" ? "Readiness recorded · final settlement is separate" : m + " milestone recorded"}
				</p>
			))}
			{run.blockers?.map((b) => (
				<p role="alert" key={b}>
					{b}
				</p>
			))}
			{active ? (
				<p className="font-medium">
					{active.status === "gate" ? "Decision needed" : "Inspect receipt"} ·{" "}
					{labels[active.name] ?? active.name}
				</p>
			) : (
				!run.outcome &&
				!run.blockers?.length && (
					<>
						<p>{waiting || (busy ? "Waiting for the operations below" : reason)}</p>
						{!busy && nextAction && (
							<p className="text-muted-foreground">
								{waiting && reason && reason !== waiting && !reason.startsWith("$/") && reason + " · "}
								{nextAction}
							</p>
						)}
					</>
				)
			)}
			{run.steps.map((step) => {
				const identity = JSON.stringify([
					hostId,
					id,
					run.run,
					step.path,
					step.revision,
					step.attempt,
					step.key,
					step.evidence,
				]);
				const groupId = step.location?.group ?? "";
				const group = groups.get(groupId);
				return (
					<div key={identity} className="space-y-1 border-t border-border pt-2">
						{!!step.location?.calls?.length && (
							<p className="text-muted-foreground">
								{step.location.calls.join(" → ")}
								{step.location.round ? " · round " + step.location.round : ""}
							</p>
						)}
						{group?.[0] === step && <Progress step={step} steps={group} group={results.get(groupId)} />}
						<div>
							{labels[step.name] ?? step.name} ·{" "}
							{step.failed ? "failed" : step.status === "delivered" ? "delivered to queue" : step.status}
							{step.agentSession && (
								<button
									type="button"
									className="ml-2 underline"
									onClick={() => {
										showArchived(true);
										selectAgent(step.agentSession);
									}}
								>
									{step.agentSession}
								</button>
							)}
						</div>
						{step.target && !group && <p>{target(step.target)}</p>}
						{step.status === "checking" && (
							<p>
								Receipt lookup pending. The original operation stays blocked until the receiver confirms its
								status.
							</p>
						)}
						{step.decision && (
							<p>
								{step.decision.choice} · {step.decision.actor} {step.decision.notes}
							</p>
						)}
						{(step.status === "gate" || step.status === "inspection") && step.key && step.evidence ? (
							<Control
								identity={identity}
								step={step}
								send={async (action) => {
									const { error } = await clientForSessionHost(hostId).POST(
										"/api/v1/sessions/{sessionId}/workflow/run",
										{
											params,
											body: {
												run: run.run,
												revision: step.revision,
												key: step.key!,
												evidence: step.evidence!,
												...action,
											},
										},
									);
									await query.refetch();
									if (error) throw apiErrorException(error);
								}}
							/>
						) : (
							<details>
								<summary>
									{step.location?.branch && step.received ? step.location.branch + " report · " : ""}Attempt{" "}
									{step.attempt}
								</summary>
								{step.agentSettings && <p>{step.agentSettings}</p>}
								{step.agentTurn && <p>Turn {step.agentTurn}</p>}
								<Documents step={step} />
								{step.detail && !step.decision && <Report detail={step.detail} />}
								<p className="text-muted-foreground">
									{step.path} {step.target}
								</p>
							</details>
						)}
					</div>
				);
			})}
		</section>
	);
}
