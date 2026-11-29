import { useTranslation } from "react-i18next";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { components } from "../../api/schema";
import { clientForSessionHost } from "../lib/host-clients";
import { apiErrorException } from "../lib/api-error-exception";
import { apiErrorMessage } from "../lib/api-client";
import { useAgentReadinessQuery } from "../hooks/useAgentReadinessQuery";
import { sessionReviewsQueryKey } from "../lib/session-reviews";
import { ReviewerPicker } from "./ReviewerPicker";
import { Button } from "./ui/button";

type Settings = components["schemas"]["TaskReviewerSettings"];

export const taskReviewerSettingsKey = (sessionId: string, hostId?: string) =>
	["task-reviewer-settings", hostId, sessionId];

export function useTaskReviewerSettings(sessionId: string, hostId?: string) {
	const { t } = useTranslation();
	return useQuery({
		queryKey: taskReviewerSettingsKey(sessionId, hostId),
		refetchInterval: 10_000,
		queryFn: async () => {
			const { data, error } = await clientForSessionHost(hostId).GET(
				"/api/v1/sessions/{sessionId}/reviews/settings",
				{ params: { path: { sessionId } } },
			);
			if (error) throw apiErrorException(error, t("reviewerSettings.loadError"));
			if (!data?.reviewers) throw new Error(t("reviewerSettings.unavailable"));
			return data;
		},
	});
}

export function TaskReviewerSettings({ sessionId, hostId }: {
	sessionId: string;
	hostId?: string;
}) {
	const { t } = useTranslation();
	const query = useTaskReviewerSettings(sessionId, hostId);
	const client = useQueryClient();
	const agents = useAgentReadinessQuery(true, hostId);
	const save = useMutation({
		mutationFn: async (settings: Settings) => {
			const { data, error } = await clientForSessionHost(hostId).PUT(
				"/api/v1/sessions/{sessionId}/reviews/settings",
				{ params: { path: { sessionId } }, body: settings },
			);
			if (error) throw apiErrorException(error, t("reviewerSettings.saveError"));
			return data!;
		},
		onSuccess: (data) => {
			client.setQueryData(taskReviewerSettingsKey(sessionId, hostId), data);
			void client.invalidateQueries({ queryKey: sessionReviewsQueryKey(sessionId, hostId) });
		},
	});
	const settings = query.data;
	const patch = (index: number, change: Partial<Settings["reviewers"][number]>) => {
		if (!settings) return;
		save.mutate({
			...settings,
			reviewers: settings.reviewers.map((reviewer, i) => i === index ? { ...reviewer, ...change } : reviewer),
		});
	};

	return (
		<section aria-label={t("reviewerSettings.label")} className="space-y-3 px-3 py-3">
			<h3 className="text-sm font-medium">{t("reviewerSettings.heading")}</h3>
			<p className="text-xs text-muted-foreground">{t("reviewerSettings.description")}</p>
			{query.isLoading && <p className="text-xs text-muted-foreground">{t("reviewerSettings.loading")}</p>}
			{(query.error || save.error) && (
				<p role="alert" className="text-xs text-error">
					{apiErrorMessage(query.error || save.error, t("reviewerSettings.saveError"))}
				</p>
			)}
			{settings?.reviewers.map((reviewer, index) => (
				<div key={reviewer.id} className="space-y-1 rounded-md border border-border/50 p-2">
					<div className="flex items-center justify-between gap-2">
						<span className="text-xs">
							{index === 0 ? t("reviewerSettings.primary") : t(
								reviewer.disabled ? "reviewerSettings.skipped" : "reviewerSettings.supporting",
								{ number: index },
							)}
						</span>
						{index > 0 && (
							<Button
								variant="ghost"
								size="sm"
								disabled={save.isPending}
								aria-label={t(reviewer.disabled ? "reviewerSettings.requireLabel" : "reviewerSettings.skipLabel", { number: index })}
								onClick={() => patch(index, { disabled: !reviewer.disabled })}
							>
								{t(reviewer.disabled ? "reviewerSettings.require" : "reviewerSettings.skip")}
							</Button>
						)}
					</div>
					<ReviewerPicker
						ariaLabel={index === 0 ? t("reviewerSettings.primaryPicker") : t("reviewerSettings.supportingPicker", { number: index })}
						allowInherit={false}
						agents={agents.data?.agents}
						hostId={hostId}
						defaultHarness={reviewer.harness}
						value={reviewer.harness}
						model={reviewer.agentConfig?.model ?? ""}
						mode={reviewer.agentConfig?.mode ?? ""}
						effort={reviewer.agentConfig?.effort ?? ""}
						disabled={save.isPending}
						onAgentChange={(harness) => patch(index, { harness, agentConfig: {} })}
						onConfigChange={(config) => patch(index, {
							agentConfig: { ...reviewer.agentConfig, model: "", mode: "", effort: "", ...config },
						})}
					/>
				</div>
			))}
		</section>
	);
}
