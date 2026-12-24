import type { components } from "../../api/schema";
import type { Definition } from "../lib/workflow-definitions";
import { formatSource, projection } from "../lib/workflow-session";

export function WorkflowPreview({ preview, original, draft }: {
	preview: components["schemas"]["WorkflowPreview"];
	original?: Definition;
	draft: Definition;
}) {
	const defaults = projection(original?.document ?? original?.source);
	const doc = projection(draft.document);
	return (
		<div className="space-y-2">
			{preview.issues?.map((issue) => (
				<p key={issue} role="alert" className="text-error">
					{issue}
				</p>
			))}
			<section className="space-y-1 break-words border-t border-border p-2">
				<h3>Preview · {preview.definition.taskType ?? "Callable only"}</h3>
				{original && <p>Changes from {original.ref} · {preview.changes?.join(", ") || "None"}</p>}
				{preview.changes?.map((k) => (
					<details key={k}>
						<summary>{k}</summary>
						<div className="grid gap-2">
							<pre className="overflow-auto max-h-56">
								Before{"\n"}{formatSource(k === "presets" ? original?.presets : defaults?.[k]) || "—"}
							</pre>
							<pre className="overflow-auto max-h-56">
								After{"\n"}{formatSource(k === "presets" ? draft.presets : doc?.[k]) || "—"}
							</pre>
						</div>
					</details>
				))}
				{preview.bindings?.map((b, i) => <p key={i}>{b}</p>)}
				{preview.definition.taskType === "implementation" && (
					<p>
						The lead keeps the task’s permissions. Review publication and merge still require the saved
						policy and current access.
					</p>
				)}
				{preview.definition.taskType && (
					<p>
						{preview.definition.taskType === "planning"
							? "Lane release requires explicit acceptance."
							: "Lane release requires readiness or confirmed merge under Auto Merge."}
					</p>
				)}
				{preview.workflowPublisher && <p>GitHub publisher · @{preview.workflowPublisher.login} · COMMENT review</p>}
				{preview.panelRoles && <p>Required reviewers in order · {preview.panelRoles.join(" → ")}. Check the roster and GitHub account when selecting this workflow for a task.</p>}
				{preview.actions?.includes("ao.submitReview") && (
					<p>
						Agents share the checkout and have separate conversations. AO publishes one combined comment review through the approved GitHub account. Each pass can start{" "}
						{preview.panelRoles?.length} task agents, plus permitted retries.
					</p>
				)}
				{!!preview.readers?.length && (
					<p>
						Each agent shares the task worktree and uses its usual tools. Reported USD counts toward
						task and group limits when enabled for the harness.
					</p>
				)}
				<p>
					{preview.maxTurns} initial turns at most · {preview.width} parallel branches{" "}
					{preview.reactive && "· Event handlers can run repeatedly"}
				</p>
				<p>{preview.calls?.join(" · ")}</p>
				<p>{preview.actions?.join(" · ")}</p>
				{preview.readers?.map((r) => (
					<details key={r.role}>
						<summary className="cursor-pointer">
							{r.role} · {r.harness} · {r.model} · {r.effort}
						</summary>
						<p className="whitespace-pre-wrap">{r.instructions}</p>
						{preview.readerContracts
							?.filter((c) => c.role === r.role)
							.map((c) => (
								<div key={c.role}>
									<p>
										{Object.entries(c.inputs ?? {})
											.map(([k, t]) => k + " · " + t)
											.join(", ")}{" "}
										→ {c.returns}
									</p>
									<p className="font-mono text-xs">{c.output}</p>
								</div>
							))}
					</details>
				))}
			</section>
		</div>
	);
}
