import { useState } from "react";
import type { components } from "../../api/schema";
import { label, operation } from "../lib/workflow-language";
import { Button } from "./ui/button";
import { subtle } from "./AgentTemplateSummary";

type Answer = components["schemas"]["WorkflowSampleAnswer"];
const field = "block mt-1 w-full min-w-0 rounded-md border border-border bg-background p-2 text-sm";

export function SampleReply({ request, answer, pending, save }: {
	request: components["schemas"]["WorkflowSampleRequest"]; answer?: Answer; pending: boolean; save: (answer: Answer) => void;
}) {
	const { key, kind, choices, required, suggestion } = request;
	const [value, change] = useState(answer?.value || suggestion || choices?.[0] || (kind === "confirmation" ? "confirm" : ""));
	const [notes, write] = useState(answer?.notes ?? "");
	const decision = kind === "decision";
	const missing = required?.includes(value) && !notes.trim();
	function review(approved: boolean) {
		change(JSON.stringify({
			approved, summary: approved ? "No issues found" : "Check the boundary",
			requiredChanges: approved ? [] : [{ file: "upload", severity: "high", description: "Size limit missing", recommendation: "Check the upload size" }],
			suggestions: [],
		}, null, 2));
	}
	return <section className="space-y-2 rounded-lg border border-border bg-surface p-3">
		<h3 className="font-semibold">{pending ? "Supply a sample" : "Change sample reply"}</h3>
		{choices && <label className="block">{decision ? "Decision" : "Event"}
			<select className={field} value={value} onChange={e => change(e.target.value)}>
				{choices.map(c => <option key={c} value={c}>{decision ? label(c) : operation(c)}</option>)}
			</select>
		</label>}
		{decision && <label className="block">Example notes
			<textarea className={field} required={required?.includes(value)} value={notes} rows={2} onChange={e => write(e.target.value)} />
			{missing && <span>Notes required for {value}</span>}
		</label>}
		{kind === "review" && <div className="flex flex-wrap gap-2">
			<Button size="sm" variant="outline" onClick={() => review(true)}>Approval</Button>
			<Button size="sm" variant="outline" onClick={() => review(false)}>Request changes</Button>
		</div>}
		{kind === "file" && <label className="block">Sample file name<input className={field} value={value} onChange={e => change(e.target.value)} /></label>}
		{(kind === "record" || kind === "review") && <label className="block">Sample result · JSON or YAML
			<textarea spellCheck={false} className={field + " font-mono text-xs"} rows={6} value={value} onChange={e => change(e.target.value)} />
		</label>}
		<p className={subtle}>Replay replaces later replies with fresh example values. A prompt alone cannot predict an answer.</p>
		<div className="flex flex-wrap gap-2">
			<Button size="sm" disabled={!value.trim() || missing} onClick={() => save({ key, value, notes: notes || undefined })}>
				{kind === "confirmation" ? "Sample confirmation" : pending ? "Supply and continue" : "Replay with changes"}
			</Button>
			{!pending && <Button size="sm" variant="outline" onClick={() => save({ key, value: "" })}>Leave unanswered</Button>}
		</div>
	</section>;
}
