import { linearCadence, linearExample, linearGuidance, linearPermission, linearRule, linearSamples, linearSource, linearTitle, priorities } from "../../../../packages/product-ui/src/linear-source";
import { LinearPicker, type LinearPickerState } from "../../../../packages/product-ui/src/LinearPicker";
import { openingFacts, openingFor, openingValues, openingValue, openingReference, openingTitle, guidance, workflowTitle, workflowPermission, workflowSource, conclusions, attemptTitle, attemptReference } from "../../../../packages/product-ui/src/workflow-source";
import { ProductExternalLink } from "../../renderer/components/ProductExternalLink";
import { WorkflowPicker, type Picker } from "../../../../packages/product-ui/src/WorkflowPicker";
import { mergeSource, mergeLabel, mergeHint, mergeSample } from "../../../../packages/product-ui/src/automation-merge";
import { useId, useRef, useState } from "react";
import { CircleCheck, Filter, Minus, Plus, Zap } from "../../renderer/components/app-icons";
import { SettingsOptionMenu } from "../../renderer/components/settings/SettingsOptionMenu";
import { Button } from "../../renderer/components/ui/button";
import {
	Dialog, DialogClose, DialogContent, DialogDescription, DialogTitle, DialogTrigger,
	settingsDialogBodyClass, settingsDialogContentClass, settingsDialogFooterClass, settingsDialogHeaderClass,
} from "../../renderer/components/ui/dialog";
import { Input } from "../../renderer/components/ui/input";
import type { RemoteHost } from "../../renderer/lib/remote-hosts";
import { control, field } from "./AutomationSchedule";
import { Filters, time } from "./AutomationShared";
import type { Draft } from "./automation-draft";
import {
	taskCompletion, conditions, fieldLabel, fields, operators, predicate, reasonText, scopeLabel,
	type Entry, type Sample, type Source, type Subscription, type Trigger,
} from "./automation-events";
import { useEventPreview, type Automation, type Capabilities } from "./automation-queries";

const empty: Subscription = { source: taskCompletion, scope: "", permission: "", rules: [], match: "all" };

export function TriggerFields({ draft, change, entries, caps, source, picker, linear }: {
	draft: Draft; change: (patch: Partial<Draft>) => void; entries: Entry[]; picker: Picker; linear: LinearPickerState; caps: Capabilities; source?: Source;
}) {
	const sub = draft.subscription ?? empty;
	const merge = sub.source === mergeSource;
	const scopes = entries.filter(e => e.source.id === sub.source);
	const scopeTitle = merge ? "Repository" : "Source project";
	const update = (patch: Partial<Subscription>) => change({ subscription: { ...sub, ...patch } });
	const choices = source ? fields(source) : [];
	const first = choices.find(f => f.name === (merge ? "targetBranch" : "taskType")) ?? choices[0];
	const types = useId();
	const add = useRef<HTMLButtonElement>(null);
	const { rules, github } = sub;
	const isLinear = sub.linear !== undefined;
	const tasks = entries.filter(e => e.source.id === taskCompletion);
	return <>
		<div className={field}>Trigger
			<SettingsOptionMenu aria-label="Trigger" triggerClassName={control} value={draft.event ? github ? github.opening ?? "github" : sub.source : "timer"}
				options={[{ value: "timer", label: "Schedule" }, { value: taskCompletion, label: "AO · Task completed", disabled: !tasks.length },
					...(merge || entries.some(e => e.source.id === mergeSource) ? [{ value: mergeSource, label: mergeLabel }] : []),
					...(linear.workspaces.length || isLinear ? [{ value: linearSource, label: linearTitle }] : []),
					...(picker.connections.length || github ? [{ value: "github", label: workflowTitle }] : []),
					...picker.available.map(({ source, title }) => ({ value: source, label: title }))]}
				onChange={kind => {
					if (kind === "timer") change({ event: false });
					else if (kind === linearSource) change({ event: true, subscription: isLinear ? sub : { ...empty, source: linearSource, permission: linearPermission,
						linear: linear.workspaces.length === 1 ? linear.workspaces[0].value : "" } });
					else if (kind === "github" || openingFor(kind)) {
						const opening = openingFor(kind);
						const next = picker.selectKind(kind, github);
						change({ event: true, subscription: github && github.opening === opening?.source ? sub : { ...empty,
							source: opening?.source ?? workflowSource, scope: next.repository, permission: opening?.permission ?? workflowPermission, github: next } });
					} else change({ event: true, subscription: kind === sub.source ? sub : { ...empty, source: kind } });
				}} />
		</div>
		{draft.event && isLinear && <LinearPicker picker={linear}
			update={(linear, scope, rules) => update({ linear, scope, rules, match: "all" })}
			choice={(label, value, options, onChange) => <div className={field}>{label}
				<SettingsOptionMenu aria-label={label} triggerClassName={control} searchable value={value}
					placeholder={"Choose " + label.toLowerCase()} options={options} onChange={onChange} />
			</div>}
			action={(label, click) => <Button variant="quiet" onClick={click}>{label}</Button>} />}
		{draft.event && !isLinear && <>
			{github ? <WorkflowPicker picker={picker} selection={github} scope={sub.scope}
				update={(github, scope) => update({ github, scope })}
				choice={(label, value, options, onChange) => <div className={field}>{label}
					<SettingsOptionMenu aria-label={label} triggerClassName={control} searchable value={value}
						placeholder={"Choose " + label.toLowerCase()} options={options} onChange={onChange} />
				</div>}
				action={(label, click) => <Button variant="quiet" onClick={click}>{label}</Button>} /> : <>
			<div className={field}>{scopeTitle}
				<SettingsOptionMenu aria-label={scopeTitle} triggerClassName={control} value={sub.scope} searchable
					placeholder={sub.scope || (merge ? "Choose a repository" : "Choose a source project")}
					options={scopes.map(({ source: { scope } }) => {
						const name = !merge && caps.workspaceProjects?.[scope];
						return { value: scope, label: name && name !== scope ? name + " · " + scope : scopeLabel(scope) || scope };
					})}
					onChange={scope => update({ scope, permission: scopes.find(e => e.source.scope === scope)!.source.permission })} />
			</div>
			<p className="text-xs text-muted-foreground">{merge ? mergeHint : "Only new, successfully completed root tasks qualify. Cancelled tasks and automation descendants are ignored."}</p></>}
			{source && <>
				<datalist id={types}>{[...new Set(source.examples?.map(event => event.fields?.taskType?.text).filter(Boolean))]
					.map(value => value && <option key={value} value={value} />)}</datalist>
				<div className="flex flex-wrap items-center justify-between gap-2">
					<h3 className="font-semibold">Filters</h3>
					<Filters choices={["Match all", "Match any"]} value={sub.match === "any" ? "Match any" : "Match all"}
						change={mode => update({ match: mode === "Match any" ? "any" : "all" })} />
				</div>
				{!rules.length && sub.match === "any" && <p role="alert">Add a filter or choose Match all.</p>}
				{rules.map((rule, i) => {
					const spec = choices.find(f => f.name === rule.field);
					const patch = (changes: Partial<typeof rule>) => update({ rules: rules.map((r, index) => index === i ? { ...r, ...changes } : r) });
					const invalid = !predicate(rule, source);
					const options = openingValues(rule.field);
					return <fieldset key={i} className="min-w-0 space-y-2">
						<legend className="sr-only">Filter {i + 1}</legend>
						<div className="grid gap-2 @lg:grid-cols-3">
							<div className={field}>Field
								<SettingsOptionMenu aria-label="Field" value={rule.field} triggerClassName={control} placeholder={rule.field}
									options={choices.map(f => ({ value: f.name, label: fieldLabel(f.name) }))}
									onChange={name => {
										if (name !== rule.field) patch({ field: name, operator: operators(choices.find(f => f.name === name)!)[0], input: "" });
									}} />
							</div>
							<div className={field}>Condition
								<SettingsOptionMenu aria-label="Condition" value={rule.operator} triggerClassName={control} disabled={!spec}
									placeholder={rule.operator} onChange={operator => patch({ operator })}
									options={spec ? operators(spec).map(value => ({ value, label: conditions[value] })) : []} />
							</div>
							{options || spec?.type === "boolean" || rule.field === "conclusion" ? <div className={field}>Value
								<SettingsOptionMenu aria-label="Value" value={rule.input} triggerClassName={control} placeholder="Choose a value"
									options={options?.map(([value, label]) => ({ value, label })) ?? (rule.field === "conclusion" ? [...new Set([...conclusions, rule.input].filter(Boolean))] : ["true", "false"]).map(value => ({ value, label: value }))} onChange={input => patch({ input })} />
							</div> : <label className={field}>Value
								<Input className={control} value={rule.input} aria-invalid={invalid} list={rule.field === "taskType" ? types : undefined} spellCheck={false}
									placeholder={spec?.type === "integer" ? "Whole number" : rule.field === "taskType" ? "implementation" : "Enter a value"}
									onChange={e => patch({ input: e.target.value })} />
							</label>}
						</div>
						<div className="flex flex-wrap items-center justify-end gap-2">
							{invalid && <p role="alert" className="mr-auto text-xs text-destructive">Check the field, condition and value or remove this filter.</p>}
							<Button variant="quiet" onClick={() => {
								update({ rules: rules.filter((_, index) => index !== i), match: rules.length === 1 ? "all" : sub.match });
								add.current?.focus();
							}}><Minus />Remove filter</Button>
						</div>
					</fieldset>;
				})}
				<Button ref={add} variant="quiet" disabled={!first || rules.length >= 32}
					onClick={() => update({ rules: [...rules, { field: first.name, operator: operators(first)[0], input: "" }] })}><Plus />Add filter</Button>
			</>}
		</>}
	</>;
}

// The local task reader uses the daemon observer's default tick. Unlike managed
// providers it may have no explicit nextPollAt. Never extrapolate a run time.
export function EventCard({ trigger, enabled, status, workflow, resource, linearSummary }: { linearSummary?: string; workflow?: string; resource?: string; trigger: Trigger; enabled: boolean; status: string }) {
	return <div className="space-y-2 rounded-xl border bg-muted/50 p-4">
		<span className="flex items-center gap-2"><Zap className="size-4" />{status}</span>
		{trigger.source === linearSource ? <>
			<h3 className="text-xl font-semibold">When a label is added</h3>
			{linearSummary && <p className="text-xs">{linearSummary}</p>}
			<details className="text-xs select-text"><summary className="cursor-pointer">Exact rule</summary>{linearRule(trigger)}</details>
			<p className="text-xs text-muted-foreground">{linearCadence}</p>
		</> : <>
		<h3 className="text-xl font-semibold">{openingFor(trigger.source)?.title ?? (trigger.source === workflowSource ? "When a workflow finishes" : trigger.source === mergeSource ? "When AO merges a PR" : "When a task completes")}</h3>
		{openingFor(trigger.source) ? <p className="text-xs text-muted-foreground">{resource}{enabled && " · About every minute"}</p> : trigger.source === workflowSource ? <p className="text-xs text-muted-foreground">
			GitHub · {resource && resource + " · "}{workflow || "Workflow " + trigger.scope?.split(".")[1]}{enabled && " · About every minute"}
		</p> :
		<p className="text-xs text-muted-foreground">Source · {scopeLabel(trigger.scope)}{enabled && " · Every 15 seconds by default"}</p>}
		{!!trigger.filters?.length && <div className="space-y-1 text-xs">
			<p className="font-medium">{trigger.match === "any" ? "Match any" : "Match all"}</p>
			{trigger.filters.map(({ field, operator, value }, i) =>
				<p key={i} className="select-text whitespace-pre-wrap">{fieldLabel(field)} {conditions[operator]?.toLowerCase() ?? operator} {openingValue(field, String(value.text ?? value.integer ?? value.boolean))}</p>)}
		</div>}
		</>}
		<p className="border-t pt-2 text-xs text-muted-foreground">Read-only source · Polling only</p>
	</div>;
}

export function PollStatus({ entry, item, stale }: { entry?: Entry; item: Automation; stale: boolean }) {
	const health = entry?.health;
	const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
	const paused = !item.enabled || !!item.archivedAt;
	return <div className="space-y-1 text-xs text-muted-foreground">
		{paused && <p>Polling paused. New events won’t start a run.</p>}
		{stale && <p role="alert" className="text-warning">Source unavailable. Your saved rules are unchanged. Last known checks may be stale.</p>}
		{health && <>
			<p>Last check · {health.checkedAt ? time(health.checkedAt, zone, true) : "Pending"}</p>
			{!paused && !stale && <p>Next check · {health.nextPollAt ? time(health.nextPollAt, zone, true) : "Time unavailable"}</p>}
			{(stale || health.failure) && health.succeededAt && <p>Last verified · {time(health.succeededAt, zone, true)}</p>}
			{entry.source.id === linearSource ? linearGuidance(health) && <p className="text-warning">{linearGuidance(health)}</p> : entry.source.resource ? guidance(health, entry.source.id) && <p className="text-warning">{guidance(health, entry.source.id)}</p>
				: health.failure && <p className="text-warning">Check failed · {health.failure}</p>}
			{health.resyncRequired && <p className="text-warning">Review resync in Event sources.</p>}
			{health.more && <p>More events pending.</p>}
			{health.gaps > 0 && <p className="text-warning">Coverage gaps · {health.gaps}</p>}
		</>}
	</div>;
}

export function Evidence({ sample, names = [], compact }: { sample: Sample; names?: string[]; compact?: boolean }) {
	const reference = attemptReference(sample);
	const opening = openingReference(sample);
	const keys = new Set([...names, ...Object.keys(sample.fields ?? {}).filter(name =>
		(!compact || ["conclusion", "branch", "event", "taskType", "outcome", "automationOrigin", "completionReason"].includes(name)))]);
	keys.delete("runLink");
	keys.delete("link");
	return <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-xs select-text">
		{Array.from(keys, name => {
			const v = sample.fields?.[name];
			const value = v?.text ?? v?.boolean ?? v?.integer;
			return <div key={name} className="contents">
				<dt className="text-muted-foreground">{fieldLabel(name)}</dt>
				<dd className="whitespace-pre-wrap">{value == null ? "Missing" : value === "" ? "Empty" : openingValue(name, String(value))}</dd>
			</div>;
		})}
		{!compact && opening && <><dt>GitHub</dt><dd><ProductExternalLink className="text-primary underline" href={opening}>{opening}</ProductExternalLink></dd></>}
		{!compact && reference && <><dt>GitHub attempt</dt><dd>{reference}</dd></>}
	</dl>;
}

export function useFilterTest(host: RemoteHost, item?: Automation, trigger?: Trigger, source?: Source, live = false) {
	const [open, setOpen] = useState(false);
	const samples = trigger?.source === linearSource ? linearSamples(trigger) : source?.examples?.slice(0, 50) ?? [];
	const body = trigger && (open || live) ? { automationId: item?.id, trigger, samples } : undefined;
	const preview = useEventPreview(host, body, item?.revision);
	const decisions = preview.isEnabled && !preview.isFetching && !preview.error ? preview.data : undefined;
	return { open, setOpen, samples, preview, live, decisions, ready: !!body && (!samples.length || !!decisions) };
}

export function SavedEventTest({ host, item, source }: { host: RemoteHost; item: Automation; source: Source }) {
	const test = useFilterTest(host, item, item.trigger, source);
	return item.trigger && <EventTest test={test} source={source} trigger={item.trigger} />;
}

export function EventTest({ test, source, trigger }: { test: ReturnType<typeof useFilterTest>; source: Source; trigger: Trigger }) {
	const { open, setOpen, samples, preview, live, decisions } = test;
	const linear = trigger.source === linearSource;
	const count = decisions?.filter(d => d.matched).length;
	const status = !samples.length ? "No sample events available." : preview.error ? "Preview unavailable." : !decisions ? "Checking examples…" :
		!count ? "No examples matched. Adjust the filters to test again." : count + " of " + samples.length + " examples matched.";
	return <div className="flex flex-wrap items-center gap-2">
		<Dialog open={open} onOpenChange={setOpen}>
			<DialogTrigger asChild><Button variant="ghost"><Filter />Test filters</Button></DialogTrigger>
			<DialogContent className={settingsDialogContentClass} showCloseButton={false}>
				<DialogTitle className={settingsDialogHeaderClass}>Test filters</DialogTitle>
				<div className={settingsDialogBodyClass + " [overflow-wrap:anywhere]"}>
					<DialogDescription className="rounded-md bg-interactive-active p-3">Using sample events. No agent will run and the poll position will stay unchanged.</DialogDescription>
					{linear && <p className="text-xs select-text">{linearRule(trigger)}</p>}
					<div className="divide-y">{decisions?.map(({ reason, matched }, i) => {
						const sample = samples[i];
						const Icon = matched ? CircleCheck : Minus;
						return <div key={i} className="flex gap-2 py-3">
							<Icon className={matched ? "size-4 shrink-0 text-success" : "size-4 shrink-0 text-muted-foreground"} />
							<div className="min-w-0 flex-1 space-y-1">
								<strong>{linear ? sample.fields?.issueKey.text + " · " + priorities[sample.fields?.priority.integer!] : source.id === mergeSource ? mergeSample(sample) : openingTitle(sample) || attemptTitle(sample) || sample.fields?.taskId?.text || sample.id}</strong>
								<p>{matched ? "Would run" : "Skipped"} · {linear ? linearExample(reason, sample, i) : source.id === mergeSource && (matched || reason === "filter") ? "Target " + sample.fields?.targetBranch?.text : reasonText(reason, sample)}</p>
								{openingFor(source.id) ? <p className="text-xs text-muted-foreground">{openingFacts(sample)}</p> :
									!linear && source.id !== mergeSource && <Evidence compact sample={sample} names={[...source.required ?? [], ...trigger.filters ?? []].map(p => p.field)} />}
							</div>
						</div>;
					})}</div>
					<p role="status">{status}</p>
					{preview.error && <div role="alert">{preview.error.message} <Button variant="secondary" onClick={() => void preview.refetch()}>Retry preview</Button></div>}
				</div>
				<div className={settingsDialogFooterClass}><DialogClose asChild><Button>Done</Button></DialogClose></div>
			</DialogContent>
		</Dialog>
		{live && <span className="text-xs text-muted-foreground" role="status">{status}</span>}
	</div>;
}
