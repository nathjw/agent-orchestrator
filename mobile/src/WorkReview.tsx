import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { Bot, Brain, ChevronDown, ChevronUp, CircleUserRound, Clock, Gauge, Hash, ListChecks, ListOrdered, Rocket, Server, ShieldCheck,
	UserCheck, Workflow, Users } from "lucide-react";
import { operation } from "../../frontend/src/renderer/lib/workflow-run-labels";
import { implementationRef } from "../../packages/product-ui/src/workflow-default";
import { types } from "./discovery";
import type { Host } from "./hosts";
import type { QueueReview } from "./queueItemForm";
import { rolePolicy } from "./queuePolicy";
import type { LaunchReview } from "./taskLaunch";
import { launchAutomation, outputs, purpose, requirements, selection, taskMemories, workflowName, type Brief } from "./workSettings";
import { AgentFacts, agentName, capitalise, Cost, Disclosure, ExecutionFacts, Fact, join, panelAccess, proposer, ReviewerFacts, reviewersActive, roleLabel } from "./WorkFacts";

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
		{long && <button className="inline-action" aria-expanded={expanded} aria-controls={id} onClick={() => {
			if (expanded) ref.current?.scrollIntoView({ block: "start" });
			expand(!expanded);
		}}>{expanded ? <ChevronUp /> : <ChevronDown />}{expanded ? "Show less" : "Show full brief"}</button>}
	</div>;
}

function ExecutionDetails({ children }: { children: ReactNode }) {
	const anchor = useRef(0);
	const [open, setOpen] = useState(false);
	return <Disclosure open={open} scrollOnOpen toggle={button => {
		const body = button.closest(".sheet-body");
		if (body) {
			if (open) body.scrollTop = anchor.current;
			else anchor.current = body.scrollTop;
		}
		setOpen(!open);
	}}>
		<dl className="review-facts">{children}</dl>
	</Disclosure>;
}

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
	const active = reviewersActive(planning, autoReview, defaults.workersRequestReview);
	// In an outgoing queue request, omitting agentConfig means the editor left
	// the overrides at Default. Normalize only the display copy.
	const reviewers = saved ? [saved.reviewer, ...saved.additionalReviewers ?? []].map(
		({ harness, agentConfig = {} }) => ({ harness, agentConfig })) : s.reviewers ?? defaults.reviewers;
	const customReviewers = !queue && !planning && !!s.reviewers;
	const panel = preview?.panel;
	const warnings = new Set([panel?.blocker, panel?.currentIssue, ...panel?.rows?.map(row => row.blocker) ?? []]);
	return <section className="launch-summary">
		<div className="review-intro">
			<div className="review-target"><Server aria-hidden /><span>{host.label} / {project}{lane && " · " + lane}</span></div>
			<h3>{brief.title.trim() || types[s.taskType] + " task"}</h3>
			<ReviewBrief prompt={brief.prompt} />
			{source?.raisedByAgent && <small>Proposed by {proposer(source.raisedByAgent)}</small>}
		</div>
		{!!brief.files.length && <section className="review-files"><strong>Files to send to {project}</strong>{attachments}</section>}
		<Notice queue={queue} planning={planning} merge={!!autoMerge} retry={retry} blocked={!!review.issues.length} />
		{source?.error && <p>Previous item error · {source.error}</p>}
		{!!preview?.humanSteps?.length && <strong>Requires a later human decision · {preview.humanSteps.join(", ")}</strong>}
		{queue && !!groupCost?.pendingStops && <p role="alert">Group cost stops pending · Check the group on Desktop.</p>}
		{children}
		<ExecutionFacts autoReview={!planning && autoReview} autoMerge={!planning && autoMerge}>
			{queue && <Fact name="Prerequisites" icon={ListChecks}>{queue.prerequisites.length ?
				queue.prerequisites.map((d, i) => <div key={i}>Requires {d}</div>) : "None"}</Fact>}
			<Fact name="Workflow" icon={Workflow}>{workflowTitle}</Fact>
			{s.output && <Fact name="Output" icon={ListChecks}>{outputs[s.output]}</Fact>}
			<Fact name="Lead" icon={Bot}>{roleLabel(defaults.worker, {
				mode: defaults.config.mode, model: model?.label || model?.id || modelId, effort: effort || model?.defaultEffort,
			})}</Fact>
			{(s.account || options.accounts.length > 1) && <Fact name="Account" icon={UserCheck}>{join(login, sameLogin && account?.id)}</Fact>}
			<Fact name="Approval policy" icon={ShieldCheck}>{access}</Fact>
			<Fact name="Memories" icon={Brain}>{memory}</Fact>
			<Cost budget={s.budget} />
			{group && <Fact name="Group limit" icon={Gauge}>{group.name} · {!groupCost ? "Unknown" :
				groupCost.maxCostUsd == null ? "Unlimited" : "$" + groupCost.maxCostUsd + " USD"} · Shared</Fact>}
			<AgentFacts agents={saved?.taskAgents} />
			{panel?.active && <Fact name="Workflow panel" icon={ShieldCheck} stack>{panelAccess(queue ? undefined : defaults)}</Fact>}
			{(active || customReviewers) && <ReviewerFacts reviewers={reviewers} inactive={!active} panel={panel} />}
			{!planning && !autoReview && defaults.workersRequestReview && <Fact name="Lead instruction" icon={UserCheck}>Request PR reviews</Fact>}
		</ExecutionFacts>
		<ExecutionDetails>
			<Fact name="Workflow" icon={Workflow} note={<>
				{workflow && <>{purpose(workflow)} {requirements(workflow)}</>}
				{preview?.maxTurns != null && <span className="review-turns">Up to {preview.maxTurns} initial agent {preview.maxTurns === 1 ? "turn" : "turns"}. Later events can add work.</span>}
			</>}>{workflow ? join(workflow.ref, "Revision " + workflow.revision) : workflowTitle}</Fact>
			{!planning && <Fact name="Auto Review" icon={UserCheck}>{queue ? "Work item" : s.autoReview === undefined ? "Project default" : "Task override"}</Fact>}
			<Fact name="Account" icon={CircleUserRound} stack>{join(lead, login, account?.email && account.id, !s.account && "Host default")}</Fact>
			{(queue || active || customReviewers) && <ReviewerFacts reviewers={reviewers} inactive={!active} panel={panel}
				agents={active ? options.agents : options.reviewerAgents ?? options.agents} />}
			{[...warnings].map(warning => warning && <Fact key={warning} name="Review panel" icon={ShieldCheck} stack>
				<span role="alert">{warning}</span>
			</Fact>)}
			<AgentFacts agents={saved?.taskAgents} />
			{preview?.readers?.map((r, i) => <Fact key={i} name={r.role} icon={Bot} stack note={r.account}>
				{join(agentName(r.harness), r.model, r.effort)}
			</Fact>)}
			{preview?.assignments?.map((a, i) => <Fact key={i} name={a.step} icon={Workflow} stack>
				{join(a.agent, a.session, a.workflow, a.path)}
			</Fact>)}
			{!!possible.length && <Fact name="Possible actions" icon={ListChecks} stack>{possible.map(operation).join(" · ")}</Fact>}
			<Fact name="Host and project" icon={Server} note={host.address}>{host.label} / {project} · Chat</Fact>
			{group && <Fact name="Task group" icon={Users} stack>{group.name} · {group.id} · Revision {group.revision}</Fact>}
			{queue && <>
				<Fact name="Work item" icon={ListOrdered} stack>{join(lane, capitalise(queue.body.category),
					source ? "Revision " + source.revision : "New work item")}</Fact>
				{source && <Fact name="Item ID" icon={Hash} stack>{source.id}</Fact>}
				<Fact name="Lane ID" icon={Hash} stack>{queue.body.laneId}</Fact>
				{queue.dependencies.map((d, i) => <Fact key={i} name="Prerequisite" icon={ListChecks} stack>{d}</Fact>)}
			</>}
			{!!actions.length && <Fact name="Workflow action IDs" icon={Hash} stack>{actions.join(", ")}</Fact>}
		</ExecutionDetails>
	</section>;
}
