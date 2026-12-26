import { conversationPolicy } from "../lib/workflow-language";
import { useState } from "react";
import type { components } from "../../api/schema";
import { agentAccountLabel, useAgentAccounts } from "../hooks/useAgentAccounts";
import { agentLabel } from "../lib/agent-options";
import { modelIdLabel, readableModelLabel } from "../lib/model-labels";
import { workflowName } from "../lib/workflow-definitions";
import { Button } from "./ui/button";

type Panel = components["schemas"]["WorkflowPanelPreview"];
type Agent = components["schemas"]["WorkflowPanelAgent"];

function roleName(role?: string) {
	if (!role) return "Extra reviewer";
	return workflowName(role);
}
function position(index: number) {
	return index ? "Supporting " + index : "Primary";
}

function AgentChoice({ agent, label, empty }: { agent?: Agent; label: string; empty: string }) {
	const model = agent?.model || "default";
	return (
		<div className="min-w-0">
			<div className="text-xs text-muted-foreground @min-[34rem]:hidden">{label}</div>
			{agent ? (
				<>
					<div className="font-medium">{agentLabel(agent.harness)}</div>
					<div className="text-muted-foreground" title={model}>
						{model.includes("/") || model.startsWith("[") ? modelIdLabel(model) : readableModelLabel(model)} ·{" "}
						{readableModelLabel(agent.effort || "default")}
					</div>
					{agent.account && <div className="text-xs text-muted-foreground">Account · {agent.account}</div>}
				</>
			) : (
				<span className="text-muted-foreground">{empty}</span>
			)}
		</div>
	);
}

export function WorkflowPanelComparison({
	panel,
	preview,
	hostId,
	applied,
	queued,
	pending,
	apply,
	undo,
}: {
	panel: Panel;
	preview?: components["schemas"]["WorkflowPreview"];
	hostId?: string;
	applied: boolean;
	queued: boolean;
	pending: boolean;
	apply?: () => void;
	undo?: () => void;
}) {
	const [expanded, setExpanded] = useState(false);
	const rows = panel.rows ?? [];
	const { data: accounts = [] } = useAgentAccounts(
		!!hostId && rows.some((r) => !!r.current?.account || !!r.required?.account),
		hostId,
	);
	const withLabel = (agent?: Agent) => {
		const account = agent?.account && accounts.find((a) => a.id === agent.account);
		return account && agent ? { ...agent, account: agentAccountLabel(account, accounts) } : agent;
	};
	const policies = new Map(preview?.assignments?.filter(a => a.workflow === preview.panelWorkflow)
		.map(a => [a.agent, a.session]));
	const count = rows.filter((row) => row.role).length;
	const matched = rows.filter((row) => row.action === "Keep").length;
	const blocked = rows.filter((row) => row.blocker).length;
	const ready = !blocked && !panel.blocker && (applied || panel.matches);
	const changes = (["Change", "Move", "Add", "Remove"] as const).flatMap((action) => {
		const n = rows.filter((row) => row.action === action).length;
		return n ? [action + " " + n] : [];
	});
	const target = queued ? "this work item" : "this task";
	const source = applied ? "Before · " + panel.source : panel.source;
	const grid = "grid grid-cols-2 gap-x-3 gap-y-2 px-3 py-2 @min-[34rem]:grid-cols-[1fr_1.3fr_1.3fr_6rem]";
	return (
		<section
			aria-label="Review panel"
			className="@container w-full min-w-0 rounded-xl border border-border bg-card text-[13px] leading-5 text-foreground [overflow-wrap:anywhere]"
		>
			<div className="flex flex-wrap items-center justify-between gap-2 p-3">
				<div role="status">
					<h3 className="text-sm font-medium">
						Review panel · {count} {count === 1 ? "reviewer" : "reviewers"}
					</h3>
					<p className="text-muted-foreground">
						{ready
							? applied
								? "Selected for " + target + "."
								: "Already matches · " + panel.source
							: blocked
								? blocked + " unavailable"
								: matched + " of " + count + " match · " + changes.join(" · ")}
					</p>
				</div>
				{ready && (
					<div className="flex flex-wrap items-center gap-1">
						<Button
							type="button"
							variant="outline"
							size="sm"
							aria-expanded={expanded}
							onClick={() => setExpanded(!expanded)}
						>
							{expanded ? "Hide comparison" : "Compare settings"}
						</Button>
						{undo && (
							<Button type="button" variant="quiet" size="sm" onClick={undo}>
								Undo
							</Button>
						)}
					</div>
				)}
			</div>
			{panel.blocker && (
				<p role="alert" className="px-3 pb-3 text-error">
					{panel.blocker}
				</p>
			)}
			{[...policies.values()].includes("reuse") && <p className="px-3 pb-2 text-muted-foreground">
				Continue applies to later revisions of the same PR. Other PRs start separately.
			</p>}
			{(!ready || expanded) && (
				<>
					<div
						className={
							grid + " hidden border-t border-border bg-muted/40 text-xs text-muted-foreground @min-[34rem]:grid"
						}
					>
						<span>Role in order</span>
						<span>{source}</span>
						<span>Workflow requires</span>
						<span>{applied ? "Result" : "Proposed"}</span>
					</div>
					<ol>
						{rows.map((row, i) => (
							<li key={i} className={grid + " border-t border-border/70"}>
								<div className="min-w-0">
									<div className="font-medium">{roleName(row.role)}</div>
									<div className="text-xs text-muted-foreground">
										{row.role && policies.has(row.role) && <p>{conversationPolicy(policies.get(row.role))}</p>}
										{position(row.action === "Remove" && row.from ? row.from - 1 : i)}
									</div>
								</div>
								<div className="col-start-2 row-start-1 justify-self-end @min-[34rem]:col-start-4 @min-[34rem]:justify-self-start">
									<span className={row.action === "Keep" ? "text-muted-foreground" : "font-medium"}>{row.action}</span>
									{row.action !== "Remove" && row.from && (
										<div className="text-xs text-muted-foreground">from {position(row.from - 1)}</div>
									)}
								</div>
								<AgentChoice label={source} agent={withLabel(row.current)} empty="No reviewer" />
								<AgentChoice label="Workflow requires" agent={withLabel(row.required)} empty="No slot" />
								{row.blocker && (
									<p role="alert" className="col-span-full text-error">
										{row.blocker}
									</p>
								)}
							</li>
						))}
					</ol>
				</>
			)}
			<div className="flex flex-wrap items-center gap-3 border-t border-border p-3">
				<div className="min-w-0 flex-1 basis-52 text-muted-foreground">
					<p>Auto Review on · Reviewers share the task worktree. Each pass and any corrections can incur charges.</p>
					{!ready && (
						<p>
							Only for {target}. {queued ? "Queue and project defaults" : "Project reviewers"} stay unchanged.
						</p>
					)}
				</div>
				{!ready && apply && (
					<Button type="button" disabled={pending || !panel.key || !!blocked || !!panel.blocker} onClick={apply}>
						Use these reviewers
					</Button>
				)}
			</div>
		</section>
	);
}
