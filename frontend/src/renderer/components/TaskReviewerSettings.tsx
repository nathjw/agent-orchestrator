import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { components } from "../../api/schema";
import { clientForSessionHost } from "../lib/host-clients";
import { apiErrorException } from "../lib/api-error-exception";
import { apiErrorMessage } from "../lib/api-client";
import { useAgentReadinessQuery } from "../hooks/useAgentReadinessQuery";
import { sessionReviewsQueryKey } from "../lib/session-reviews";
import { ConfigMemoryOptIn } from "./MemoryOptIn";
import { ReviewerPicker } from "./ReviewerPicker";
import { SettingsOptionMenu } from "./settings/SettingsOptionMenu";
import { Button } from "./ui/button";

type Settings = components["schemas"]["TaskReviewerSettings"];
type Reviewer = Settings["reviewers"][number];
const MAX_REVIEWERS = 9;

export const taskReviewerSettingsKey = (sessionId: string, hostId?: string) =>
	["task-reviewer-settings", hostId, sessionId];

export function useTaskReviewerSettings(sessionId: string, hostId?: string) {
	return useQuery({
		queryKey: taskReviewerSettingsKey(sessionId, hostId),
		refetchInterval: 10_000,
		queryFn: async () => {
			const { data, error } = await clientForSessionHost(hostId).GET(
				"/api/v1/sessions/{sessionId}/reviews/settings",
				{ params: { path: { sessionId } } },
			);
			if (error) throw apiErrorException(error, "Unable to load reviewer settings");
			if (!data?.reviewers) throw new Error("Reviewer settings are unavailable on this host");
			return data;
		},
	});
}

export function TaskReviewerSettings({ sessionId, hostId }: {
	sessionId: string;
	hostId?: string;
}) {
	const query = useTaskReviewerSettings(sessionId, hostId);
	const [draft, setDraft] = useState<Reviewer | null>(null);
	const client = useQueryClient();
	const agents = useAgentReadinessQuery(true, hostId);
	const save = useMutation({
		mutationFn: async (settings: Settings) => {
			const { data, error } = await clientForSessionHost(hostId).PUT(
				"/api/v1/sessions/{sessionId}/reviews/settings",
				{ params: { path: { sessionId } }, body: settings },
			);
			if (error) throw apiErrorException(error, "Unable to save reviewer settings");
			return data!;
		},
		onSuccess: (data) => {
			client.setQueryData(taskReviewerSettingsKey(sessionId, hostId), data);
			void client.invalidateQueries({ queryKey: sessionReviewsQueryKey(sessionId, hostId) });
		},
	});
	const session = useQuery({
		queryKey: ["review-memory-project", hostId, sessionId],
		queryFn: async () => {
			const { data, error } = await clientForSessionHost(hostId).GET("/api/v1/sessions/{sessionId}", {
				params: { path: { sessionId } },
			});
			if (error) throw error;
			return data;
		},
	});
	const settings = query.data;
	const patch = (index: number, change: Partial<Settings["reviewers"][number]>) => {
		if (!settings || save.isPending) return;
		save.mutate({
			...settings,
			reviewers: settings.reviewers.map((reviewer, i) => i === index ? { ...reviewer, ...change } : reviewer),
		});
	};

	return (
		<section aria-label="Task reviewers" className="space-y-3 px-3 py-3">
			<h3 className="text-sm font-medium">Reviewers</h3>
			<p className="text-xs text-muted-foreground">Reviewer settings apply to retries and future reviews. Current attempts keep their settings. Skipping a supporting reviewer also releases the main reviewer’s wait.</p>
			{query.isLoading && <p className="text-xs text-muted-foreground">Loading reviewer settings…</p>}
			{(query.error || save.error) && (
				<p role="alert" className="text-xs text-error">
					{apiErrorMessage(query.error || save.error, "Unable to save reviewer settings")}
				</p>
			)}
			{settings?.reviewers.map((reviewer, index) => (
				<div key={reviewer.id} className="space-y-1 rounded-md border border-border/50 p-2">
					<div className="flex items-center justify-between gap-2">
						<span className="text-xs">
							{index === 0 ? "Main reviewer · required" : (reviewer.disabled ? `Supporting reviewer ${index} · skipped` : `Supporting reviewer ${index}`)}
						</span>
						{index > 0 && (
							<Button
								variant="ghost"
								size="sm"
								disabled={save.isPending}
								aria-label={reviewer.disabled ? `Require supporting reviewer ${index}` : `Skip supporting reviewer ${index}`}
								onClick={() => patch(index, { disabled: !reviewer.disabled })}
							>
								{reviewer.disabled ? "Require" : "Skip"}
							</Button>
						)}
					</div>
					<ReviewerControls
						reviewer={reviewer}
						label={index === 0 ? "Main reviewer harness and model" : `Supporting reviewer ${index} harness and model`}
						approvalLabel={index === 0 ? "Main reviewer approval" : `Supporting reviewer ${index} approval`}
						agents={agents.data?.agents}
						hostId={hostId}
						projectId={session.data?.session?.projectId}
						disabled={save.isPending}
						onChange={(change) => patch(index, change)}
					/>
				</div>
			))}
			{settings && (draft ? (
				<div className="space-y-2 rounded-md border border-border/50 p-2">
					<h4 className="text-xs font-medium">New supporting reviewer</h4>
					<ReviewerControls
						reviewer={draft}
						label="New reviewer harness and model"
						approvalLabel="New reviewer approval"
						agents={agents.data?.agents}
						hostId={hostId}
						projectId={session.data?.session?.projectId}
						disabled={save.isPending}
						onChange={(change) => setDraft({ ...draft, ...change })}
					/>
					<p className="text-xs text-muted-foreground">Joins the next review. The main reviewer drafts independently, then waits for all required supporting reports before publishing.</p>
					<div className="flex justify-end gap-2">
						<Button variant="ghost" size="sm" disabled={save.isPending} onClick={() => { setDraft(null); save.reset(); }}>Cancel</Button>
						<Button size="sm" disabled={save.isPending || settings.reviewers.length >= MAX_REVIEWERS} onClick={() => save.mutate(
							{ ...settings, reviewers: [...settings.reviewers, draft] },
							{ onSuccess: () => setDraft(null) },
						)}>Add reviewer</Button>
					</div>
				</div>
			) : (
				<Button variant="outline" size="sm" disabled={save.isPending || settings.reviewers.length >= MAX_REVIEWERS} onClick={() => {
					save.reset();
					setDraft({ id: crypto.randomUUID(), harness: settings.reviewers[0].harness, agentConfig: {}, disabled: false });
				}}>Add reviewer</Button>
			))}
			{settings && settings.reviewers.length >= MAX_REVIEWERS && <p className="text-xs text-muted-foreground">Up to eight supporting reviewers can be configured.</p>}
		</section>
	);
}

function ReviewerControls({ reviewer, label, approvalLabel, agents, hostId, projectId, disabled, onChange }: {
	reviewer: Reviewer;
	label: string;
	approvalLabel: string;
	projectId?: string;
	agents?: components["schemas"]["AgentReadinessSnapshot"][];
	hostId?: string;
	disabled: boolean;
	onChange: (change: Partial<Reviewer>) => void;
}) {
	return <>
		<ConfigMemoryOptIn hostId={hostId} projectId={projectId} harness={reviewer.harness} value={reviewer.agentConfig?.useMemories} disabled={disabled} onChange={useMemories => onChange({agentConfig: {...reviewer.agentConfig, useMemories}})} />
		<ReviewerPicker
			ariaLabel={label}
			allowInherit={false}
			agents={agents}
			hostId={hostId}
			defaultHarness={reviewer.harness}
			value={reviewer.harness}
			model={reviewer.agentConfig?.model ?? ""}
			mode={reviewer.agentConfig?.mode ?? ""}
			effort={reviewer.agentConfig?.effort ?? ""}
			disabled={disabled}
			onAgentChange={(harness) => onChange({ harness, agentConfig: {useMemories: reviewer.agentConfig?.useMemories} })}
			onConfigChange={(config) => onChange({
				agentConfig: { ...reviewer.agentConfig, model: "", mode: "", effort: "", ...config },
			})}
		/>
		<div className="flex items-center justify-between gap-2 text-xs">
			<span>Approval</span>
			<ReviewerPermissions
				label={approvalLabel}
				harness={reviewer.harness}
				value={reviewer.agentConfig?.permissions ?? ""}
				disabled={disabled}
				onChange={(permissions) => onChange({ agentConfig: {
					...reviewer.agentConfig, permissions: permissions as components["schemas"]["AgentConfig"]["permissions"],
				} })}
			/>
		</div>
	</>;
}

// Reviewer launch policy differs from worker/project defaults. These adapters
// apply explicit approvals in their supported interfaces; the others keep
// their fixed reviewer policy regardless of a saved override.
function ReviewerPermissions({ harness, value, label, disabled, onChange }: {
	harness: string;
	value: string;
	label: string;
	disabled: boolean;
	onChange: (value: string) => void;
}) {
	if (harness !== "codex" && harness !== "opencode-v2" && harness !== "deepseek-harness") {
		return <span aria-label={label} title="This harness uses a fixed reviewer policy; approval overrides are not supported." className="text-muted-foreground">Fixed reviewer policy</span>;
	}
	return <SettingsOptionMenu
		aria-label={label}
		value={value || "default"}
		disabled={disabled}
		triggerClassName="w-fit"
		options={[
			{ value: "default", label: "Read-only (default)" },
			{ value: "auto", label: "Auto" },
			{ value: "accept-edits", label: "Accept edits" },
			{ value: "bypass-permissions", label: "Bypass permissions" },
		]}
		onChange={(next) => { if (!disabled) onChange(next); }}
	/>;
}
