import { useId, useLayoutEffect, useRef, type ReactNode } from "react";
import { Bot, ChevronDown, CodeXml, Gauge, GitMerge, ListTree, ShieldCheck, UserCheck, type LucideIcon } from "lucide-react";
import type { components } from "../../frontend/src/api/schema";
import { getAgentIdentity } from "../../packages/product-ui/src/agents";
import { reviewerName, rolePolicy } from "./queuePolicy";
import "./work-review.css";

type Schema = components["schemas"];
export const join = (...values: (string | undefined | false | null)[]) => values.filter(Boolean).join(" · ");
export const agentName = (id: string) => getAgentIdentity(id).label;
export const capitalise = (value: string) => value.charAt(0).toUpperCase() + value.slice(1);
export const proposer = ({ name, sessionId }: Schema["WorkQueueAgent"]) => join(name, sessionId !== name && sessionId);

export function Fact({ icon: Icon, name, children, note, stack, anchor }: {
	icon: LucideIcon; name: string; children: ReactNode; note?: ReactNode; stack?: boolean; anchor?: string;
}) {
	return <div data-anchor={anchor} className={"review-fact" + (stack || note ? " long" : "")}>
		<dt><Icon aria-hidden />{name}</dt>
		<dd>{children}{note && <small>{note}</small>}</dd>
	</div>;
}

export function Cost({ budget }: { budget?: string | number | null }) {
	return <Fact name="Max cost" icon={Gauge}>{budget == null || budget === "" ? "Unlimited" : "$" + budget + " USD"} · Whole task</Fact>;
}

function Automation({ name, enabled, icon }: { name: string; enabled: boolean; icon: LucideIcon }) {
	return <Fact name={name} icon={icon}><span className={enabled ? "enabled" : undefined}>{enabled ? "On" : "Off"}</span></Fact>;
}

export function ExecutionFacts({ children, autoReview, autoMerge }: {
	children: ReactNode; autoReview?: boolean; autoMerge?: boolean;
}) {
	return <div className="execution-facts">
		<dl className="review-facts">{children}</dl>
		{autoReview !== undefined && <dl className="review-automation">
			<Automation name="Auto Review" enabled={autoReview} icon={UserCheck} />
			<Automation name="Auto Merge" enabled={!!autoMerge} icon={GitMerge} />
		</dl>}
	</div>;
}

export function Disclosure({ children, open, toggle, technical, anchor, scrollOnOpen }: {
	children: ReactNode; open: boolean; toggle: (button: HTMLButtonElement) => void; technical?: boolean; anchor?: string; scrollOnOpen?: boolean;
}) {
	const id = useId();
	const trigger = useRef<HTMLButtonElement>(null);
	useLayoutEffect(() => {
		if (open && scrollOnOpen) trigger.current?.scrollIntoView?.({ block: "start" });
	}, [open, scrollOnOpen]);
	const Icon = technical ? CodeXml : ListTree;
	return <div className="execution-details">
		<button className="inline-action" ref={trigger} data-anchor={anchor} aria-controls={id} aria-expanded={open} onClick={event => toggle(event.currentTarget)}>
			<Icon aria-hidden />{technical ? "Technical details" : "Execution details"}<ChevronDown aria-hidden />
		</button>
		<div id={id} hidden={!open}>{children}</div>
	</div>;
}

export function roleDetails(config?: Schema["AgentConfig"], current?: Schema["WorkflowPanelAgent"]) {
	const model = current?.model || config?.model;
	const effort = current?.effort || config?.effort;
	// An empty role configuration defers to the provider. A missing historical
	// configuration gives no evidence of what was selected.
	const inherited = config && !config.mode;
	const modelLabel = model === "default" ? "Provider default" : model || (inherited ? "Provider default" : "Model unavailable");
	const effortLabel = effort === "xhigh" ? "Extra high" : effort === "default" ? "Default effort" :
		effort ? capitalise(effort) : inherited ? "Default effort" : "Effort unavailable";
	return { modelLabel, effortLabel };
}

export function roleLabel(harness?: string, config?: Schema["AgentConfig"], current?: Schema["WorkflowPanelAgent"]) {
	if (!harness) return "Not configured";
	const { modelLabel, effortLabel } = roleDetails(config, current);
	return join(agentName(harness), config?.mode, modelLabel, effortLabel);
}

export function AgentFacts({ agents }: { agents?: Schema["AgentPreset"][] }) {
	return agents?.map(a => <Fact key={a.name} name={"Agent · " + a.name} icon={Bot}
		note={join("On demand", a.agentConfig?.permissions ? rolePolicy(a.harness, a.agentConfig.permissions).summary : "Policy unavailable",
			a.useMemories && "Memories requested")}>
		{roleLabel(a.harness, a.agentConfig)}
	</Fact>);
}

export function reviewersActive(planning: boolean, autoReview: boolean, workersRequestReview?: boolean) {
	return !planning && (autoReview || !!workersRequestReview);
}

export function panelAccess(defaults?: Schema["SessionManagerTaskLaunchDefaults"]) {
	const policy = defaults?.config.permissions;
	const label = defaults && policy && policy !== "default" ? " (" + rolePolicy(defaults.worker, policy).summary + ")" : "";
	return "Workflow panel agents use project worker permissions" + label + ". Supported agents use configured memories automatically.";
}

export function ReviewerFacts({ reviewers, inactive, panel, agents }: {
	reviewers: Schema["DomainReviewerConfig"][]; inactive?: boolean; panel?: Schema["WorkflowPanelPreview"];
	agents?: Schema["AgentReadinessSnapshot"][];
}) {
	return reviewers.map((r, i) => {
		if (!r?.harness) return null;
		// Current describes this slot. Required and From describe a proposed replacement or move.
		const row = panel?.rows?.[i];
		const current = row?.current?.harness === r.harness && (row.action !== "Remove" || row.from === i + 1)
			? row.current : undefined;
		const access = rolePolicy(r.harness, r.agentConfig?.permissions, true);
		const login = agents && (current?.account || agents.find(a => a.id === r.harness)?.authentication.account?.email);
		return <Fact key={i} name={reviewerName(i)} icon={ShieldCheck}
			note={panel?.active ? login : join(inactive && "Inactive", access.summary, r.agentConfig?.useMemories && "Memories requested", login)}>
			{roleLabel(r.harness, r.agentConfig, current)}
		</Fact>;
	});
}
