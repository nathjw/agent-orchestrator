import { linearExample, linearRule, linearSamples, linearSource, linearTitle, priorities } from "../../packages/product-ui/src/linear-source";
import { LinearPicker, type LinearPickerState } from "../../packages/product-ui/src/LinearPicker";
import { mergeHint, mergeSource, mergeLabel, mergeSample } from "../../packages/product-ui/src/automation-merge";
import { WorkflowPicker, type Picker } from "../../packages/product-ui/src/WorkflowPicker";
import { openingFor, openingValue, openingValues, openingFacts, openingTitle, workflowSource, attemptTitle, conclusions, workflowFacts, workflowTitle } from "../../packages/product-ui/src/workflow-source";
import { useState, type ReactNode } from "react";
import { Check, CircleCheck, ListFilter, Minus, Plus, X } from "lucide-react";
import { completion, buildTrigger, fieldLabels, reasonLabel, removeRule, scopeName, sourceFor, testSamples, triggerLabel, type EventDraft, type Filter } from "./automationEvents";
import { type EventEntry, type PairedClient, type EventTrigger } from "./client";
import { types, useLive } from "./discovery";
import { activeEvent, type ScheduleDraft } from "./schedule";
import { Choice } from "./Choice";
import { Sheet } from "./Surface";
import { capitalise, join } from "./WorkFacts";
import { SettingRow, triggerIcon } from "./AutomationRows";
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
		{open && <Sheet back title="Test filters" close={close} actions={<button onClick={close}>Done</button>}>
			<div className="automation-review"><strong>Sample events only</strong>
				<small>No agent will run and the poll position will stay unchanged.</small></div>
			<ReadStatus query={query} name="sample decisions" client={available ? client : undefined} />
			{available && query.verified && query.value && <section className="schedule-detail">
				<strong>{query.value.filter(d => d.matched).length} of {query.value.length} would run</strong>
				<div className="schedule-rows">
				{query.value.map(({ matched, reason }, i) => {
					const event = samples[i];
					const fields = event.fields;
					return <details key={i}><summary className="task-row sample-result">
						{matched ? <CircleCheck className="schedule-success" /> : <Minus />}
						<span><strong>{linear ? join(fields?.issueKey.text, priorities[fields?.priority.integer!]) : trigger?.source === mergeSource ? mergeSample(event) : openingTitle(event) || attemptTitle(event) || fields?.taskId?.text || event.id}</strong>
							<small>{join(matched ? "Would run" : "Skipped", fields?.taskType?.text && capitalise(fields.taskType.text),
								openingFacts(event), workflowFacts(event), linear ? linearExample(reason, event, i) : trigger?.source === mergeSource && (matched || reason === "filter") ? "Target " + fields?.targetBranch?.text : !matched && reasonLabel(reason, event, trigger))}</small></span>
					</summary>
						<div className="automation-review">{Object.entries(fields ?? {}).map(([key, value]) =>
							<small key={key}>{fieldLabels[key] ?? key} · {String(Object.values(value ?? {}).find(v => v != null) ?? "—")}</small>)}</div>
					</details>;
				})}
				</div>
				<strong>Rule tested</strong>
				<small className="schedule-prompt">{linear ? linearRule(trigger) : triggerLabel(trigger, client, entry && [entry])}</small>
				{!query.value.some(d => d.matched) && <p>No examples matched. Adjust the filters to test again.</p>}
			</section>}
		</Sheet>}
	</>;
}

export interface TriggerOptions { linear: LinearPickerState; picker: Picker; client?: PairedClient; sources: EventEntry[]; automationId?: string }

export function TriggerSettings({ linear, picker, sources, client, automationId, draft, change, issue, children, close }: TriggerOptions & {
	draft: ScheduleDraft; change: (next: ScheduleDraft) => void; issue?: string; children: ReactNode; close: () => void;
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
	const [editing, edit] = useState(false);
	const [condition, setCondition] = useState<{ index: number; rule: Filter }>();
	function select(kind: string) {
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
		edit(true);
	}
	const selected = isLinear ? "linear" : github ? github.opening ?? "github" : merge ? mergeSource : event ? "event" : "timer";
	function option(kind: string, name: string, note: string, source?: string, disabled = false) {
		return <SettingRow key={kind} icon={triggerIcon(source)} title={name} note={note} action={() => select(kind)} disabled={disabled}
			selected={selected === kind} />;
	}
	if (!editing) return <Sheet back title="Choose a trigger" close={close}>
		<section className="schedule-detail">
			<strong>Time</strong>
			<div className="schedule-rows">{option("timer", "Schedule", "Daily, weekdays, intervals or custom")}</div>
			<strong>Agent Orchestrator</strong>
			<div className="schedule-rows">
				{option("event", "Task completed", "When a task completes", completion, !tasks.length)}
				{(sources.some(s => s.source.id === mergeSource) || merge) && option(mergeSource, mergeLabel, "When AO merges a PR", mergeSource)}
			</div>
			{(!!picker.connections.length || github || !!picker.available.length) && <>
				<strong>GitHub</strong>
				<div className="schedule-rows">
					{(!!picker.connections.length || github) && option("github", workflowTitle, "When a workflow finishes", workflowSource)}
					{picker.available.map(({ source, title }) => option(source, title, source.includes("pull") ? "When a pull request opens" : "When an issue opens", source))}
				</div>
			</>}
			{(!!linear.workspaces.length || isLinear) && <><strong>Linear</strong>
				<div className="schedule-rows">{option("linear", linearTitle, "When a label is added", linearSource)}</div></>}
		</section>
	</Sheet>;
	const back = () => edit(false);
	const title = isLinear ? linearTitle : github ? openingFor(github.opening)?.title ?? workflowTitle :
		merge ? mergeLabel : event ? "Task completed" : "Schedule";
	const rule = condition?.rule;
	const patch = (change: Partial<Filter>) => condition && setCondition({ ...condition, rule: { ...condition.rule, ...change } });
	const current = fields.find(f => f.name === rule?.field);
	const options = rule && openingValues(rule.field);
	return <Sheet key={selected} title={title} close={back} back closeLabel="Choose another trigger"
		actions={<>{event && <TestFilters {...{ entry, client, trigger, automationId }} />}
			<button onClick={close}><Check />Done</button></>}>
		<div className="brief-settings"><div className="setting-fields direct-fields">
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
			<div className="automation-line"><strong>Filters</strong>
				<button className="ghost" disabled={!entry || !fields.length || event.rules.length >= 32}
					onClick={() => setCondition({ index: event.rules.length, rule: ruleFor(fields.find(f => f.name === (merge ? "targetBranch" : "taskType")) ?? fields[0]) })}>
					<Plus />Add filter</button>
			</div>
			{event.rules.length > 1 && <div className="automation-segments" role="group" aria-label="Match filters">
				{(["all", "any"] as const).map(match => <button key={match} aria-pressed={event.match === match}
					onClick={() => update({ ...event, match })}>Match {match}</button>)}
			</div>}
			{event.rules.length ? <div className="schedule-rows">{event.rules.map((rule, index) =>
				<SettingRow icon={ListFilter} title={fieldLabels[rule.field] ?? rule.field} key={index}
					note={(rule.operator === "equals" ? "Is " : "Is not ") + openingValue(rule.field, rule.input)}
					action={() => setCondition({ index, rule })} />)}
			</div> : <p>All eligible events match.</p>}
			{condition && rule && <Sheet back title={condition.index === event.rules.length ? "Add filter" : "Edit filter"} close={() => setCondition(undefined)}
				actions={<><button className="secondary" onClick={() => setCondition(undefined)}>Cancel</button>
					<button disabled={!entry || !current || !buildTrigger({ ...event, rules: [rule] }, entry)}
						onClick={() => {
							const rules = [...event.rules];
							rules[condition.index] = rule;
							update({ ...event, rules });
							setCondition(undefined);
						}}>Apply</button></>}>
					<Choice label="Field" rows={fields.map(f => [f.name, fieldLabels[f.name]])} value={rule.field}
						change={value => patch(ruleFor(fields.find(f => f.name === value)!))} />
					<Choice label="Condition" value={rule.operator} change={value => patch({ operator: value as Filter["operator"] })}
						rows={(current?.operators ?? []).map(op => [op, op === "equals" ? "Is" : "Is not"])} />
					{options || rule.field === "taskType" || rule.field === "conclusion" || current?.type === "boolean" ?
						<Choice label="Value" value={rule.input} change={input => patch({ input })}
							rows={options ? [["", "Choose a value", true], ...options] : rule.field === "conclusion" ? [["", "Choose conclusion", true], ...conclusions.map(c => [c, c] as [string, string])] :
								rule.field === "taskType" ? [["", "Choose a task type", true], ...Object.entries(types).map(([key, label]): [string, string] => [key, label])] :
								[["", "Choose a value", true], ["true", "True"], ["false", "False"]]} /> :
						<label>Value<input inputMode={current?.type === "integer" ? "numeric" : "text"} maxLength={4096}
							value={rule.input} onChange={e => patch({ input: e.target.value })} /></label>}
					{condition.index < event.rules.length && <button className="ghost danger" onClick={() => {
						update(removeRule(event, condition.index));
						setCondition(undefined);
					}}><X />Remove filter</button>}
			</Sheet>}
			{issue && <p role="alert">{issue}</p>}
			</>}
		</>}
		</div></div>
	</Sheet>;
}
