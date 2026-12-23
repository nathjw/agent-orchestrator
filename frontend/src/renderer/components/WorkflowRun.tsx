import { useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { clientForSessionHost } from "../lib/host-clients";
import { apiErrorException } from "../lib/api-error-exception";
import type { components } from "../../api/schema";

type Step = components["schemas"]["WorkflowStepView"];
function Decision({
	step,
	send,
}: {
	step: Step;
	send: (choice: string, notes: string, requestId: string) => Promise<void>;
}) {
	const [notes, setNotes] = useState("");
	const request = useRef({ input: "", id: "" });
	const [pending, setPending] = useState(false);
	const [error, setError] = useState("");
	async function decide(choice: string) {
		setPending(true);
		const input = JSON.stringify([choice, notes]);
		if (request.current.input !== input) request.current = { input, id: crypto.randomUUID() };
		try {
			await send(choice, notes, request.current.id);
		} catch (e) {
			setError(e instanceof Error ? e.message : "Decision could not be saved");
		} finally {
			setPending(false);
		}
	}
	return (
		<fieldset disabled={pending} className="space-y-2">
			<pre className="max-h-80 overflow-auto whitespace-pre-wrap break-words">{step.detail}</pre>
			<textarea
				className="w-full rounded border border-border bg-background p-2"
				aria-label="Decision notes"
				value={notes}
				onChange={(e) => setNotes(e.target.value)}
			/>
			<div className="flex flex-wrap gap-2">
				{step.choices?.map((choice) => (
					<button
						className="rounded border border-border px-2 py-1 disabled:opacity-50"
						type="button"
						key={choice}
						disabled={step.requireNotes?.includes(choice) && !notes.trim()}
						onClick={() => decide(choice)}
					>
						{choice}
					</button>
				))}
			</div>
			{error && <p role="alert">{error}</p>}
		</fieldset>
	);
}
export function WorkflowRun({ hostId, id }: { hostId?: string; id: string }) {
	const params = { path: { sessionId: id } };
	const query = useQuery({
		queryKey: ["workflow-run", hostId, id],
		retry: false,
		refetchInterval: 5000,
		queryFn: async () => {
			const { data, error } = await clientForSessionHost(hostId).GET("/api/v1/sessions/{sessionId}/workflow/run", {
				params,
			});
			if (error) throw apiErrorException(error);
			return data;
		},
	});
	const run = query.data;
	if (!run) return null;
	return (
		<section className="space-y-2 break-words">
			<h4>Run · {run.outcome || "Active"}</h4>
			{run.blockers?.map((b) => (
				<p role="alert" key={b}>
					{b}
				</p>
			))}
			{run.steps.map((step) => (
				<div
					key={JSON.stringify([step.path, step.revision, step.attempt])}
					className="border-t border-border pt-1"
				>
					<div>
						{step.name} · {step.status}
					</div>
					{step.target && <p>{step.target}</p>}
					{step.status === "gate" && step.key && step.evidence ? (
						<Decision
							key={step.key}
							step={step}
							send={async (choice, notes, requestId) => {
								const { error } = await clientForSessionHost(hostId).POST(
									"/api/v1/sessions/{sessionId}/workflow/run",
									{
										params,
										body: {
											run: run.run,
											revision: step.revision,
											key: step.key!,
											evidence: step.evidence!,
											choice,
											notes,
											requestId,
										},
									},
								);
								await query.refetch();
								if (error) throw apiErrorException(error);
							}}
						/>
					) : (
						<details>
							<summary>Attempt {step.attempt}</summary>
							<p>{step.path}</p>
							{step.usage && (
								<p>
									{step.usage.harness} · {step.usage.model} ·{" "}
									{step.usage.costUSD == null ? "Cost unavailable" : "$" + step.usage.costUSD + " USD"}
									{step.usage.inputTokens != null && " · " + step.usage.inputTokens + " input tokens"}
									{step.usage.outputTokens != null && " · " + step.usage.outputTokens + " output tokens"}
								</p>
							)}
							<pre className="whitespace-pre-wrap">{step.detail}</pre>
						</details>
					)}
				</div>
			))}
		</section>
	);
}
