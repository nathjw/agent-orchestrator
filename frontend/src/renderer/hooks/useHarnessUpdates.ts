import { apiErrorException } from "../lib/api-error-exception";
import { queryOptions } from "@tanstack/react-query";
import type { components } from "../../api/schema";
import { appI18n } from "../i18n";
import type { AgentId } from "../lib/agent-options";
import { apiErrorCode, apiErrorDetails } from "../lib/api-client";
import { clientForSessionHost } from "../lib/host-clients";
import type { AgentAuthPlan } from "./useAgentAuth";
import type { AgentReadiness } from "./useAgentReadinessQuery";

export type InstallJob = components["schemas"]["InstallJob"];
export const installerQueryKey = ["agent-installers"] as const;
export const installJobsQueryKey = ["agent-install-jobs"] as const;
export const installerQueryKeyForHost = (hostId?: string) => hostId ? [...installerQueryKey, hostId] as const : installerQueryKey;
export const installJobsQueryKeyForHost = (hostId?: string) => hostId ? [...installJobsQueryKey, hostId] as const : installJobsQueryKey;
const INSTALL_JOB_POLL_MS = 1_000;

export async function fetchInstallers(hostId?: string): Promise<components["schemas"]["AgentInstallPlan"][]> {
	const { data, error } = await clientForSessionHost(hostId).GET("/api/v1/agents/installers");
	if (error || !data) throw apiErrorException(error, appI18n.t("settings.harness.loadFailed"));
	return data.agents;
}

export async function fetchInstallJobs(hostId?: string): Promise<InstallJob[]> {
	const { data, error } = await clientForSessionHost(hostId).GET("/api/v1/agents/install-jobs");
	if (error || !data) throw apiErrorException(error, appI18n.t("settings.harness.loadFailed"));
	return data.jobs;
}

export function installersQueryOptions(hostId?: string) {
	return queryOptions({ queryKey: installerQueryKeyForHost(hostId), queryFn: () => fetchInstallers(hostId), staleTime: 60_000 });
}

/** One jobs query per host, shared by the notice and the Harness page; it polls only while a job runs. */
export function installJobsQueryOptions(hostId?: string) {
	return queryOptions({
		queryKey: installJobsQueryKeyForHost(hostId),
		queryFn: () => fetchInstallJobs(hostId),
		retry: false,
		refetchInterval: (query) => query.state.data?.some(isActiveInstallJob) ? INSTALL_JOB_POLL_MS : false,
	});
}

export function isActiveInstallJob(job?: Pick<InstallJob, "status">): boolean {
	return job?.status === "running" || job?.status === "waiting_for_idle" || job?.status === "installing" || job?.status === "verifying";
}

/** An update queued until the harness's sessions are idle. */
export function isWaitingForIdleJob(job?: Pick<InstallJob, "status">): boolean {
	return job?.status === "waiting_for_idle";
}

/** How long a waiting update reads as normal before it names what it waits for. */
export const IDLE_WAIT_DETAIL_MS = 5 * 60_000;

/** Cancels an update still waiting for idle sessions; sessions are left untouched. */
export async function cancelHarnessUpdate(agentId: AgentId, hostId?: string): Promise<InstallJob> {
	const { data, error } = await clientForSessionHost(hostId).POST("/api/v1/agents/{agent}/install/cancel", { params: { path: { agent: agentId } } });
	if (error || !data) throw apiErrorException(error, appI18n.t("settings.harness.cancelUpdateFailed"));
	return data;
}

export function isFailedInstallJob(job?: Pick<InstallJob, "status">): boolean {
	return job?.status === "failed" || job?.status === "unsupported" || job?.status === "interrupted";
}

export function upsertInstallJob(current: InstallJob[] | undefined, next: InstallJob): InstallJob[] {
	return [...(current ?? []).filter((job) => job.target !== next.target), next];
}

export function installedAgentIds(readiness?: AgentReadiness): Set<AgentId> {
	return new Set((readiness?.agents ?? []).filter((agent) => agent.installation.state === "installed").map((agent) => agent.id as AgentId));
}

/** A harness that must sign in before AO updates it or loads its models. */
export function needsHarnessLogin(plan: Pick<AgentAuthPlan, "action"> | undefined, authState: string | undefined): boolean {
	return Boolean(plan && plan.action !== "instructions" && authState === "unauthorized");
}

/**
 * Sessions that keep an update from starting: they must end first
 * (update-while-running is off), or one is still starting.
 */
export type HarnessInUse = {
	count: number;
	sessionIds: string[];
	level: "blocked" | "idle";
	starting: boolean;
};

/** Reads a 409 HARNESS_ACTIVE into the sessions it names. */
export function harnessInUseFromError(error: unknown): HarnessInUse | undefined {
	// An older daemon refuses without details; its message is shown as before.
	const details = apiErrorDetails(error);
	if (apiErrorCode(error) !== "HARNESS_ACTIVE" || !details) return undefined;
	const ids = (value: unknown) => Array.isArray(value) ? value.filter((id): id is string => typeof id === "string") : [];
	const sessionIds = [...new Set([...ids(details.sessionIds), ...ids(details.reviewerSessionIds)])];
	return {
		count: typeof details.count === "number" ? details.count : sessionIds.length,
		sessionIds,
		level: "blocked",
		starting: details.starting === true,
	};
}

