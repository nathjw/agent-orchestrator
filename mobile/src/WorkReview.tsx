import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { Bot, Brain, ChevronDown, Clock, Gauge, GitMerge, ListChecks, ListTree, Rocket, Server, ShieldCheck,
	UserCheck, Workflow, type LucideIcon } from "lucide-react";
import { operation } from "../../frontend/src/renderer/lib/workflow-run-labels";
import { getAgentIdentity } from "../../packages/product-ui/src/agents";
import { implementationRef } from "../../packages/product-ui/src/workflow-default";
import { types } from "./discovery";
import type { Host } from "./hosts";
import type { QueueReview } from "./queueItemForm";
import { reviewerName, rolePolicy } from "./queuePolicy";
import type { LaunchReview } from "./taskLaunch";
import { launchAutomation, outputs, purpose, requirements, selection, taskMemories, workflowName, type Brief } from "./workSettings";
import "./work-review.css";

// A fast preview can put the confirmation under a second tap on Review.
export function useReviewOpening() {
	const [opening, protect] = useState(false);
	useEffect(() => {
		if (!opening) return;
		const timer = setTimeout(() => protect(false), 350);
		return () => clearTimeout(timer);
	}, [opening]);
	return [opening, protect] as const;
}

function ReviewBrief({ prompt }: { prompt: string }) {
	const id = useId();
	const ref = useRef<HTMLDivElement>(null);
	const [expanded, expand] = useState(false);
	const [long, measure] = useState(false);
	useLayoutEffect(() => {
		const el = ref.current!;
		if (expanded || typeof ResizeObserver === "undefined") return;
		const observer = new ResizeObserver(() => measure(el.scrollHeight > el.clientHeight + 1));
		observer.observe(el);
		return () => observer.disconnect();
	}, [expanded, prompt]);
	return <div>
		<div ref={ref} className={"review-brief" + (expanded ? "" : " bounded")}>
			<span>Brief</span><bdi id={id} role="group" aria-label="Brief to send" tabIndex={0}>{prompt}</bdi>
		</div>
		{long && <button className="ghost" aria-expanded={expanded} aria-controls={id} onClick={() => {
			if (expanded) ref.current?.scrollIntoView({ block: "start" });
			expand(!expanded);
		}}>{expanded ? "Show less" : "Show full brief"}</button>}
	</div>;
}

function Fact({ icon: Icon, name, children }: { icon: LucideIcon; name: string; children: ReactNode }) {
	return <div className="review-fact"><dt><Icon aria-hidden />{name}</dt><dd>{children}</dd></div>;
}

function Automation({ name, enabled, icon }: { name: string; enabled: boolean; icon: LucideIcon }) {
	return <Fact name={name} icon={icon}><span className={enabled ? "enabled" : undefined}>{enabled ? "On" : "Off"}</span></Fact>;
}

function Detail({ name, children }: { name: string; children: ReactNode }) {
	return <div><strong>{name}</strong>{children}</div>;
}

function ExecutionDetails({ children }: { children: ReactNode }) {
	const id = useId();
	const trigger = useRef<HTMLButtonElement>(null);
	const anchor = useRef(0);
	const [open, setOpen] = useState(false);
	useLayoutEffect(() => {
		if (open) trigger.current?.scrollIntoView?.({ block: "start" });
	}, [open]);
	return <div className="execution-details">
		<button ref={trigger} aria-controls={id} aria-expanded={open} onClick={event => {
			const body = event.currentTarget.closest(".sheet-body");
			if (body) {
				if (open) body.scrollTop = anchor.current;
				else anchor.current = body.scrollTop;
			}
			setOpen(!open);
		}}>
			<ListTree aria-hidden />Execution details<ChevronDown aria-hidden />
		</button>
		<div id={id} hidden={!open}>{children}</div>
	</div>;
}

const agentName = (id: string) => getAgentIdentity(id).label;
const join = (...values: (string | undefined | false | null)[]) => values.filter(Boolean).join(" · ");
const effortName = (value: string) => value === "xhigh" ? "Extra high" : value.charAt(0).toUpperCase() + value.slice(1);

function Notice({ queue, planning, merge, retry, blocked }: {
	queue?: QueueReview; planning: boolean; merge: boolean; retry?: boolean; blocked: boolean;
}) {
	const source = queue?.source;
	const Icon = queue ? Clock : Rocket;
	const heading = blocked ? "Resolve before " + (queue ? "approval" : "starting") :
		queue ? queue.effect : retry ? "Retry the original request" : "Start when you confirm";
	return <div className="review-notice">
		<Icon aria-hidden />
		<div><strong>{heading}</strong>
			{queue && <>{!source ? "Mark pending creates and authorizes a new work item." :
				source.draft ? "Mark pending authorizes this brief based on revision " + source.revision + "." :
				"Save pending authorizes your update to revision " + source.revision + "."} </>}
			{retry && "AO checks the original receipt and reuses the same request ID. "}
			{planning ? "Planning results require acceptance. PR automation stays off." : <>
				{queue ? "The lead can push changes and open or update a PR." :
					"Pushes and PRs need your request or a project rule."}{" "}
				{merge ? "The host can merge when required checks pass." : "Auto Merge is off."}
			</>}
			{blocked && queue && <div>After resolution · {queue.effect}</div>}
		</div>
	</div>;
}

type ReviewProps = { host: Host; attachments: ReactNode; children: ReactNode } & (
	{ review: QueueReview; brief?: never; retry?: never } | { review: LaunchReview; brief: Brief; retry?: boolean }
);

export function WorkSummary(props: ReviewProps) {
	const { host, review, attachments, children, retry } = props;
	const queue = props.brief ? undefined : props.review;
	const brief = props.brief ? props.brief : props.review.brief;
	const { options, preview, policy, groupCost } = review;
	const { settings: s } = brief;
	const { defaults, project } = options;
	const { account, agent, model, modelId, effort, group, workflow } = selection(s, options);
	const planning = s.taskType === "planning";
	const saved = queue?.body.settings;
	const { autoReview, autoMerge } = saved ?? launchAutomation(s, options);
	const lane = queue && join(queue.lane, queue.body.parallelisable ? "Parallelisable" : "Serial");
	const source = queue?.source;
	const lead = agentName(defaults.worker);
	const login = join(account?.email || account?.id || agent?.authentication.account?.email || "Host account", account?.orgName);
	const access = saved ? join(queue?.inheritedPolicy && "Project default", rolePolicy(saved.lead.agent, saved.lead.agentConfig.permissions).summary)
		: policy?.summary || "Unconfirmed";
	const memory = saved ? defaults.worker === "claude-code" ? "Claude Code manages its own memories" : saved.useMemories ? "Requested" : "Off" :
		join(s.useMemories === true ? "On" : "Off", taskMemories(options).note);
	const workflowTitle = !workflow ? join(types[s.taskType], s.workflowRef || "Default", (!!s.workflowRef || !planning) && "Unavailable") :
		workflow.ref === implementationRef ? "Implementation v1 · Default" : join(types[s.taskType], workflowName(workflow) + " v" + workflow.ref.split("@")[1]);
	const actions = [...new Set(preview?.actions)];
	const possible = actions.filter(a => (a !== "ao.merge" || autoMerge) &&
		(a !== "ao.submitReview" || preview?.panel?.active) && (a !== "ao.requestNativeReview" || autoReview || defaults.workersRequestReview));
	const sameLogin = account?.email && options.accounts.some(a => a.id !== account.id && a.email === account.email);
	const reviewers = defaults.reviewers.flatMap((r, i) => {
		if (!r.harness || !queue && !autoReview && !defaults.workersRequestReview) return [];
		const current = preview?.panel?.rows?.[i]?.current;
		const config = r.agentConfig;
		const access = rolePolicy(r.harness, config?.permissions, true);
		return [{ name: reviewerName(i), access, agent: agentName(r.harness),
			model: current?.model || config?.model, effort: current?.effort || config?.effort,
			login: current?.account || options.agents.find(a => a.id === r.harness)?.authentication.account?.email,
			memories: config?.useMemories }];
	});
	return <section className="launch-summary">
		<div className="review-intro">
			<div className="review-target"><Server aria-hidden /><span>{host.label} / {project}{lane && " · " + lane}</span></div>
			<h3>{brief.title.trim() || types[s.taskType] + " task"}</h3>
			<ReviewBrief prompt={brief.prompt} />
			{source?.raisedByAgent && <small>Proposed by {source.raisedByAgent.name} · {source.raisedByAgent.sessionId}</small>}
		</div>
		{!!brief.files.length && <section className="review-files"><strong>Files to send to {project}</strong>{attachments}</section>}
		<Notice queue={queue} planning={planning} merge={!!autoMerge} retry={retry} blocked={!!review.issues.length} />
		{source?.error && <p>Previous item error · {source.error}</p>}
		{!!preview?.humanSteps?.length && <strong>Requires a later human decision · {preview.humanSteps.join(", ")}</strong>}
		{queue && !!groupCost?.pendingStops && <p role="alert">Group cost stops pending · Check the group on Desktop.</p>}
		{children}
		<dl className="review-facts">
			{queue && <Fact name="Prerequisites" icon={ListChecks}>{queue.prerequisites.length ?
				queue.prerequisites.map((d, i) => <div key={i}>Requires {d}</div>) : "None"}</Fact>}
			<Fact name="Workflow" icon={Workflow}>{workflowTitle}</Fact>
			{s.output && <Fact name="Output" icon={ListChecks}>{outputs[s.output]}</Fact>}
			<Fact name="Lead" icon={Bot}>{join(lead, defaults.config.mode, model?.label || model?.id || modelId || "Provider default",
				effortName(effort || model?.defaultEffort || "Default effort"))}</Fact>
			{(s.account || options.accounts.length > 1) && <Fact name="Account" icon={UserCheck}>{join(login, sameLogin && account?.id)}</Fact>}
			<Fact name="Approval policy" icon={ShieldCheck}>{access}</Fact>
			<Fact name="Memories" icon={Brain}>{memory}</Fact>
			<Fact name="Max cost" icon={Gauge}>{s.budget ? "$" + s.budget + " USD" : "Unlimited"} · Whole task</Fact>
			{group && <Fact name="Group limit" icon={Gauge}>{group.name} · {!groupCost ? "Unknown" :
				groupCost.maxCostUsd == null ? "Unlimited" : "$" + groupCost.maxCostUsd + " USD"} · Shared</Fact>}
			{saved?.taskAgents.map(a => <Fact key={a.name} name={"Agent · " + a.name} icon={Bot}>
				{join(agentName(a.harness), rolePolicy(a.harness, a.agentConfig.permissions).summary, a.useMemories && "Memories requested")}
			</Fact>)}
			{!planning && reviewers.map(r => (r.memories || !r.access.fixed && r.access.selected !== "default") &&
				<Fact key={r.name} name={r.name} icon={ShieldCheck}>{join(r.agent, r.access.summary, r.memories && "Memories requested")}</Fact>)}
			{!planning && !autoReview && defaults.workersRequestReview && <Fact name="Lead instruction" icon={UserCheck}>Request PR reviews</Fact>}
		</dl>
		<dl className="review-automation">
			<Automation name="Auto Review" enabled={!planning && autoReview} icon={UserCheck} />
			<Automation name="Auto Merge" enabled={!planning && !!autoMerge} icon={GitMerge} />
		</dl>
		<ExecutionDetails>
			<Detail name="Workflow">
				{!workflow && workflowTitle}
				{workflow && <>{join(purpose(workflow), requirements(workflow))}<br />{workflow.ref} · Workflow revision · {workflow.revision}<br /></>}
				{preview?.maxTurns != null && <>Up to {preview.maxTurns} initial agent {preview.maxTurns === 1 ? "turn" : "turns"}. Later events can add work.<br /></>}
				{!planning && <>Auto Review · {queue ? "Work item" : s.autoReview === undefined ? "Project default" : "Task override"}</>}
			</Detail>
			<Detail name="Account">{join(lead, login, account?.email && account.id, !s.account && "Host default")}</Detail>
			{reviewers.map(r => <Detail key={r.name} name={r.name}>
				{join(r.agent, r.model, r.effort, planning && "Inactive")}<br />{join(r.login, r.access.summary, r.memories && "Memories requested")}
			</Detail>)}
			{saved?.taskAgents.map(a => <Detail key={a.name} name={a.name}>
				{join("On demand", agentName(a.harness), a.agentConfig.model, a.agentConfig.effort, rolePolicy(a.harness, a.agentConfig.permissions).summary)}
			</Detail>)}
			{preview?.readers?.map((r, i) => <Detail key={i} name={r.role}>{join(agentName(r.harness), r.model, r.effort, r.account)}</Detail>)}
			{preview?.assignments?.map((a, i) => <Detail key={i} name={a.step}>{join(a.agent, a.session, a.workflow, a.path)}</Detail>)}
			{!!possible.length && <Detail name="Possible actions">{possible.map(operation).join(" · ")}</Detail>}
			<Detail name="Host and project">{join(host.label, host.address, project, "Chat")}</Detail>
			{group && <Detail name="Task group">{group.name} · {group.id} · Revision {group.revision}</Detail>}
			{queue && <Detail name="Work item">
				{source ? "Revision " + source.revision : "New work item"} · {queue.body.category} · {lane}
				{source && <div>Item ID · {source.id}</div>}<div>Lane ID · {queue.body.laneId}</div>
				{queue.dependencies.map((d, i) => <div key={i}>{d}</div>)}
			</Detail>}
			{!!actions.length && <Detail name="Workflow action IDs">{actions.join(", ")}</Detail>}
		</ExecutionDetails>
	</section>;
}
