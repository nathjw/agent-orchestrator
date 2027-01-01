import { linearExample, linearRule, linearSamples, linearSource, linearTitle, priorities } from "../../packages/product-ui/src/linear-source";
import { LinearPicker, type LinearPickerState } from "../../packages/product-ui/src/LinearPicker";
import { mergeHint, mergeSource, mergeLabel, mergeSample } from "../../packages/product-ui/src/automation-merge";
import { WorkflowPicker, type Picker } from "../../packages/product-ui/src/WorkflowPicker";
import { openingFor, openingValues, openingFacts, openingTitle, workflowSource, attemptTitle, conclusions, workflowFacts, workflowTitle } from "../../packages/product-ui/src/workflow-source";
import { useState, type ReactNode } from "react";
import { CircleCheck, ListFilter, Minus, Plus, X } from "lucide-react";
import { completion, buildTrigger, fieldLabels, reasonLabel, removeRule, scopeName, sourceFor, testSamples, type EventDraft, type Filter } from "./automationEvents";
import { type EventEntry, type PairedClient, type EventTrigger } from "./client";
import { types, useLive } from "./discovery";
import { activeEvent, type ScheduleDraft } from "./schedule";
import { Choice } from "./Choice";
import { Sheet } from "./Surface";
import { capitalise, join } from "./WorkFacts";
import { ReadStatus } from "./AutomationRun";

export function TestFilters({ client, entry, trigger, automationId }: {
	client?: PairedClient; entry?: EventEntry; trigger?: EventTrigger; automationId?: string;
}) {
	const [open, show] = useState(false);
	const close = () => show(false);
	const linear = trigger?.source === linearSource;
	const samples = linear ? linearSamples(trigger) : entry?.source.examples;
	const available = client && trigger && samples?.length && samples.length <= 50;
	const query = useLive(open && available ? client : undefined, "", open ? JSON.stringify([trigger, samples, automationId]) : "",
		(api, signal) => testSamples(api, signal, trigger!, samples!, automationId), { watch: false });
	return <>
		<button className="ghost" disabled={!available} onClick={() => show(true)}><ListFilter />Test filters</button>
		{entry && !samples?.length && <small>This host has no samples for this source.</small>}
		{open && <Sheet title="Test filters" close={close} actions={<button onClick={close}>Done</button>}>
			<p className="hint">These are sample events. No agent will run and the poll position will stay unchanged.</p>
			{linear && <small className="schedule-prompt">{linearRule(trigger)}</small>}
			<ReadStatus query={query} name="sample decisions" client={available ? client : undefined} />
			{query.verified && query.value && <section>
				{query.value.map(({ matched, reason }, i) => {
					const event = samples![i];
					const fields = event.fields;
					return <div className="task-row sample-result" key={i}>
						{matched ? <CircleCheck className="schedule-success" /> : <Minus />}
						<span><strong>{linear ? join(fields?.issueKey.text, priorities[fields?.priority.integer!]) : trigger?.source === mergeSource ? mergeSample(event) : openingTitle(event) || attemptTitle(event) || fields?.taskId?.text || event.id}</strong>
							<small>{join(matched ? "Would run" : "Skipped", fields?.taskType?.text && capitalise(fields.taskType.text),
								openingFacts(event), workflowFacts(event), linear ? linearExample(reason, event, i) : trigger?.source === mergeSource && (matched || reason === "filter") ? "Target " + fields?.targetBranch?.text : !matched && reasonLabel(reason, event, trigger))}</small></span>
					</div>;
				})}
				{!query.value.some(d => d.matched) && <p>No examples matched. Adjust the filters to test again.</p>}
			</section>}
		</Sheet>}
	</>;
}

export interface TriggerOptions { linear: LinearPickerState; picker: Picker; client?: PairedClient; sources: EventEntry[]; automationId?: string }

export function TriggerSettings({ linear, picker, sources, client, automationId, draft, change, issue, children }: TriggerOptions & {
	draft: ScheduleDraft; change: (next: ScheduleDraft) => void; issue?: string; children: ReactNode;
}) {
	const event = activeEvent(draft);
	const update = (event: EventDraft) => change({ ...draft, triggerKind: "event", event });
	const merge = event?.source === mergeSource;
	const scopes = sources.filter(s => s.source.id === (event?.source ?? completion));
	const tasks = sources.filter(e => e.source.id === completion);
	const github = event?.github;
	const isLinear = event?.linear !== undefined;
	const verified = isLinear ? linear.ready : !github || picker.selected;
	const entry = verified ? sourceFor(sources, event?.scope, isLinear ? linearSource : github ? github.opening ?? workflowSource : event?.source) : undefined;
	const trigger = event && buildTrigger(event, entry);
	const fields = entry?.source.fields ?? [];
	const ruleFor = (field: typeof fields[number]): Filter =>
		({ field: field.name, operator: field.operators[0] as Filter["operator"], input: "" });
	const patch = (index: number, change: Partial<Filter>) => event && update({ ...event,
		rules: event.rules.map((rule, i) => i === index ? { ...rule, ...change } : rule) });
	return <>
		<Choice label="Trigger" value={isLinear ? "linear" : github ? github.opening ?? "github" : merge ? mergeSource : event ? "event" : "timer"}
			rows={[["timer", "Schedule"], ["event", "AO · Task completed", !tasks.length],
				...(sources.some(s => s.source.id === mergeSource) || merge ? [[mergeSource, mergeLabel] as [string, string]] : []),
				...(linear.workspaces.length || isLinear ? [["linear", linearTitle] as [string, string]] : []),
				...(picker.connections.length || github ? [["github", workflowTitle] as [string, string]] : []),
				...picker.available.map(({ source, title }): [string, string] => [source, title])]}
			change={kind => {
				if (kind === "timer") change({ ...draft, triggerKind: "timer" });
				else if (kind === "linear") update(draft.event?.linear !== undefined ? draft.event : {
					source: linearSource, linear: linear.workspaces.length === 1 ? linear.workspaces[0].value : "", scope: "", match: "all", rules: [] });
				else if (kind === "github" || openingFor(kind)) {
					const opening = openingFor(kind)?.source;
					const prior = draft.event?.github;
					const next = picker.selectKind(kind, prior);
					update(draft.event && prior && prior.opening === opening ? draft.event :
						{ scope: next.repository, match: "all", rules: [], github: next });
				}
				else {
					const source = kind === mergeSource ? mergeSource : completion;
					const rows = sources.filter(s => s.source.id === source);
					update(draft.event && !draft.event.github && draft.event.linear === undefined && (draft.event.source ?? completion) === source ? draft.event :
						{ source, scope: rows.length === 1 ? rows[0].source.scope : "", match: "all", rules: [] });
				}
			}} />
		{!event ? children : <>
			{isLinear ? <LinearPicker picker={linear}
				update={(linear, scope, rules) => update({ source: linearSource, linear, scope, rules, match: "all" })}
				choice={(label, value, options, change) => <Choice label={label} value={value} change={change}
					rows={[["", "Choose " + label.toLowerCase(), true], ...options.map(c => [c.value, c.label] as [string, string])]} />}
				action={(label, click) => <button className="ghost" onClick={click}>{label}</button>} /> : <>
			{github ? <WorkflowPicker selection={github} scope={event.scope} picker={picker}
				update={(github, scope) => update({ ...event, github, scope })}
				choice={(label, value, options, change) => <Choice label={label} value={value} change={change}
					rows={[["", "Choose " + label.toLowerCase(), true], ...options.map(c => [c.value, c.label] as [string, string])]} />}
				action={(label, click) => <button className="ghost" onClick={click}>{label}</button>} /> : <>
			<Choice label={merge ? "Repository" : "Source project"} value={event.scope} change={scope => update({ ...event, scope })}
				rows={[["", merge ? "Choose a repository" : "Choose a source project", true], ...scopes.map(({ source: s }): [string, string] => [s.scope, scopeName(s.scope)])]} />
			<small>{merge ? mergeHint : "Only newly completed root tasks qualify. Cancelled tasks and automation descendants are excluded."}</small></>}
			<strong>Filters</strong>
			<div className="schedule-target" role="group" aria-label="Match filters">
				{(["all", "any"] as const).map(match => <button key={match} className="ghost" aria-pressed={event.match === match}
					disabled={!event.rules.length && match === "any"} onClick={() => update({ ...event, match })}>Match {match}</button>)}
			</div>
			{event.rules.map(({ field, operator, input }, i) => {
				const options = openingValues(field);
				const current = fields.find(f => f.name === field);
				return <div key={i} className="event-rule">
					<Choice label="Field" rows={fields.map(f => [f.name, fieldLabels[f.name]])} value={field}
						change={value => patch(i, ruleFor(fields.find(f => f.name === value)!))} />
					<Choice label="Condition" value={operator} change={value => patch(i, { operator: value as Filter["operator"] })}
						rows={(current?.operators ?? []).map(op => [op, op === "equals" ? "Is" : "Is not"])} />
					{options || field === "taskType" || field === "conclusion" || current?.type === "boolean" ?
						<Choice label="Value" value={input} change={input => patch(i, { input })}
							rows={options ? [["", "Choose a value", true], ...options] : field === "conclusion" ? [["", "Choose conclusion", true], ...conclusions.map(c => [c, c] as [string, string])] :
								field === "taskType" ? [["", "Choose a task type", true], ...Object.entries(types).map(([key, label]): [string, string] => [key, label])] :
								[["", "Choose a value", true], ["true", "True"], ["false", "False"]]} /> :
						<label>Value<input inputMode={current?.type === "integer" ? "numeric" : "text"} maxLength={4096}
							value={input} onChange={e => patch(i, { input: e.target.value })} /></label>}
					<button className="ghost" onClick={() => update(removeRule(event, i))}><X />Remove filter</button>
				</div>;
			})}
			{issue && <p role="alert">{issue}</p>}
			<button className="ghost" disabled={!entry || event.rules.length >= 32}
				onClick={() => update({ ...event, rules: [...event.rules, ruleFor(fields.find(f => f.name === (merge ? "targetBranch" : "taskType")) ?? fields[0])] })}>
				<Plus />Add filter</button></>}
			<TestFilters {...{ entry, client, trigger, automationId }} />
		</>}
	</>;
}
