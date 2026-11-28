import {
	type QueryClient,
	useMutation,
	useMutationState,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
import type { components } from "../../api/schema";
import { interfaceTransitionPollDelay } from "../../../../packages/shared/session/interface-transition-poll";
import { apiErrorCode, apiErrorMessage, hasTrustedApiBaseUrl } from "../lib/api-client";
import { clientForSessionHost } from "../lib/host-clients";
import { conversationQueryKey } from "./useConversation";
import { workspaceQueryKeyForHost } from "./useWorkspaceQuery";

export type SessionInterfaceTransition = components["schemas"]["SessionInterfaceTransition"];
export type SessionInterfaceTransitionStatus =
	components["schemas"]["SessionInterfaceTransitionStatusResponse"];
export type SessionInterfaceTransitionPolicy = "drain" | "interrupt";
export type SessionInterfaceTransitionHistoryPolicy = "strict" | "provider_history";
export type SessionInterfaceMode = "chat" | "tui";

type StartInterfaceTransitionInput = {
	targetMode: SessionInterfaceMode;
	policy: SessionInterfaceTransitionPolicy;
	historyPolicy?: SessionInterfaceTransitionHistoryPolicy;
	model?: string;
	reasoningEffort?: string;
};

type InterfaceTransitionMutationTarget = {
	targetSessionId: string;
	targetHostId?: string;
};

export type SessionInterfaceContext = string | null;

function mutationContext(target: InterfaceTransitionMutationTarget): SessionInterfaceContext {
	return target.targetHostId ?? null;
}

export type StartInterfaceTransitionRequest = StartInterfaceTransitionInput;

type StartInterfaceTransitionMutationInput = StartInterfaceTransitionRequest & InterfaceTransitionMutationTarget;

type AcknowledgeInterfaceTransitionNoticeMutationInput =
	InterfaceTransitionMutationTarget & {
		transitionId: string;
	};

const startInterfaceTransitionMutationKey = ["start-session-interface-transition"] as const;
const cancelInterfaceTransitionMutationKey = ["cancel-session-interface-transition"] as const;
const acknowledgeInterfaceTransitionNoticeMutationKey = [
	"acknowledge-session-interface-transition-notice",
] as const;

type InterfaceTransitionMutationState<TInput> = {
	error: unknown;
	input?: TInput;
	status: "error" | "idle" | "pending" | "success";
	submittedAt: number;
};

function useInterfaceTransitionMutations<TInput>(mutationKey: readonly unknown[]) {
	return useMutationState<InterfaceTransitionMutationState<TInput>>({
		filters: { mutationKey },
		select: (mutation) => ({
			error: mutation.state.error,
			input: mutation.state.variables as TInput | undefined,
			status: mutation.state.status,
			submittedAt: mutation.state.submittedAt,
		}),
	});
}

function summarizeInterfaceTransitionMutations<
	TInput extends InterfaceTransitionMutationTarget,
>(mutations: InterfaceTransitionMutationState<TInput>[], sessionId: string | undefined, hostId?: string) {
	let latest: InterfaceTransitionMutationState<TInput> | undefined;
	let pending: InterfaceTransitionMutationState<TInput> | undefined;
	for (const mutation of mutations) {
		const input = mutation.input;
		if (!input || input.targetSessionId !== sessionId || input.targetHostId !== hostId) continue;
		if (!latest || mutation.submittedAt >= latest.submittedAt) latest = mutation;
		if (
			mutation.status === "pending" &&
			(!pending || mutation.submittedAt >= pending.submittedAt)
		) {
			pending = mutation;
		}
	}
	const errored = !pending && latest?.status === "error" ? latest : undefined;
	return {
		error: errored ? apiErrorMessage(errored.error) : undefined,
		errorAt: errored?.submittedAt,
		isPending: Boolean(pending),
		pendingInput: pending?.input,
	};
}

function clearInterfaceTransitionMutationState(
	queryClient: QueryClient,
	mutationKey: readonly unknown[],
	sessionId: string | undefined,
	hostId?: string,
) {
	if (!sessionId) return;
	const mutationCache = queryClient.getMutationCache();
	for (const mutation of mutationCache.findAll({ mutationKey })) {
		const input = mutation.state.variables as InterfaceTransitionMutationTarget | undefined;
		if (input?.targetSessionId === sessionId && input.targetHostId === hostId && mutation.state.status !== "pending") {
			mutationCache.remove(mutation);
		}
	}
}

const activePhases = new Set<SessionInterfaceTransition["phase"]>([
	"requested",
	"preflighting",
	"draining",
	"source_stopping",
	"source_stopped",
	"target_starting",
	"activating",
]);

const cancellablePhases = new Set<SessionInterfaceTransition["phase"]>([
	"requested",
	"preflighting",
	"draining",
]);

const liveTransitionPoll = 250;

// A missing or not-yet-current native identity is transient while the
// terminal's session-start hook is arriving, and a missing workspace clears
// once Retry start sets it up. Only those readiness states are rechecked.
const readinessReasonCodes = new Set([
	"NATIVE_SESSION_MISSING",
	"NATIVE_SESSION_UNVERIFIED",
	"WORKSPACE_UNAVAILABLE",
]);

type InterfaceTransitionPollQuery = {
	state: {
		data?: SessionInterfaceTransitionStatus;
		dataUpdateCount: number;
		dataUpdatedAt: number;
		error: unknown;
		errorUpdateCount: number;
	};
};

// Budgets are keyed on the Query, not held in a hook ref: every mounted
// observer of a key runs its own refetchInterval timer, and one count per
// key is what keeps a second observer from refilling the first one's budget.
const pollBudgets = new WeakMap<
	InterfaceTransitionPollQuery,
	{ dataUpdatedAt: number; failureBase: number; readinessKey: string; readinessBase: number }
>();

function sessionGone(error: unknown): boolean {
	if (apiErrorCode(error) === "SESSION_NOT_FOUND") return true;
	const status = typeof error === "object" && error !== null ? (error as { status?: unknown }).status : undefined;
	return status === 404 || status === 410;
}

/**
 * The status poll cadence, on the schedule mobile uses (see
 * packages/shared/session/interface-transition-poll.ts): a live handoff polls
 * until it settles, failures back off 1/2/4/8s and stop after five when no
 * handoff is live, and a readiness recheck stops after ten answers per state.
 * Any data that lands (a poll, a manual recheck, or an accepted start)
 * clears the failure count, and a new phase or reason opens a fresh readiness
 * window, so a newly started transition never inherits a spent budget.
 */
export function interfaceTransitionRefetchInterval(query: InterfaceTransitionPollQuery): number | false {
	const { state } = query;
	const status = state.data;
	const readinessKey = `${status?.transition?.phase ?? ""}|${status?.reasonCode ?? ""}`;
	let budget = pollBudgets.get(query);
	if (!budget) {
		budget = { dataUpdatedAt: state.dataUpdatedAt, failureBase: state.dataUpdateCount > 0 ? state.errorUpdateCount : 0, readinessKey, readinessBase: state.dataUpdateCount };
		pollBudgets.set(query, budget);
	}
	if (budget.dataUpdatedAt !== state.dataUpdatedAt) {
		budget.dataUpdatedAt = state.dataUpdatedAt;
		budget.failureBase = state.errorUpdateCount;
	}
	if (budget.readinessKey !== readinessKey) {
		budget.readinessKey = readinessKey;
		budget.readinessBase = state.dataUpdateCount;
	}
	const consecutiveFailures = state.errorUpdateCount - budget.failureBase;
	// Sign-in-required failures cannot recover through timer retries.
	const delay = interfaceTransitionPollDelay({
		blocked: interfaceTransitionNeedsRestart(status?.transition),
		live: interfaceTransitionIsActive(status?.transition),
		livePollMs: liveTransitionPoll,
		readinessPending: Boolean(status?.reasonCode && readinessReasonCodes.has(status.reasonCode)),
		readinessAttempts: state.dataUpdateCount - budget.readinessBase,
		consecutiveFailures,
		sessionGone: consecutiveFailures > 0 && sessionGone(state.error),
	});
	return delay ?? false;
}

export function interfaceTransitionIsActive(transition?: SessionInterfaceTransition): boolean {
	return Boolean(transition && activePhases.has(transition.phase));
}

export function interfaceTransitionIsCancellable(transition?: SessionInterfaceTransition): boolean {
	return Boolean(transition && cancellablePhases.has(transition.phase));
}

export function interfaceTransitionNeedsRestart(transition?: SessionInterfaceTransition): boolean {
	// The daemon retains the active fence until target shutdown is proven;
	// this is an actionable recovery state, not ongoing progress.
	return Boolean(
		transition &&
			interfaceTransitionIsActive(transition) &&
			transition.errorCode === "TARGET_STOP_UNCONFIRMED",
	);
}

export function interfaceTransitionHasUnacknowledgedNotice(
	transition?: SessionInterfaceTransition,
): boolean {
	return Boolean(
		interfaceTransitionNeedsRestart(transition) ||
			(transition &&
				!transition.noticeAcknowledgedAt &&
				(transition.phase === "failed" || transition.phase === "recovery_required")),
	);
}

export function sessionInterfaceTransitionQueryKey(sessionId: string, context?: SessionInterfaceContext) {
	if (typeof context === "string") return ["session-interface-transition", context, sessionId] as const;
	return ["session-interface-transition", sessionId] as const;
}

function useSessionInterfaceTransitionStatusQuery(
	sessionId: string | undefined,
	context?: SessionInterfaceContext,
	hasSessionContext = false,
) {
	const hostId = typeof context === "string" ? context : undefined;
	const isLocal = context === null || !hasSessionContext;
	return useQuery({
		queryKey: sessionInterfaceTransitionQueryKey(sessionId ?? "", context),
		enabled: Boolean(sessionId && (hostId || (isLocal && hasTrustedApiBaseUrl()))),
		queryFn: async () => {
			const { data, error } = await clientForSessionHost(hostId).GET(
				"/api/v1/sessions/{sessionId}/interface-transition",
				{ params: { path: { sessionId: sessionId as string } } },
			);
			if (error) throw error;
			return data as SessionInterfaceTransitionStatus;
		},
		refetchInterval: interfaceTransitionRefetchInterval,
		// The poll schedule owns retries; a per-fetch retry would double every
		// attempt the failure budget counts.
		retry: false,
	});
}

export function useSessionInterfaceTransitionStatus(sessionId: string | undefined, context?: SessionInterfaceContext) {
	const query = useSessionInterfaceTransitionStatusQuery(sessionId, context, context !== undefined);
	return {
		status: query.data,
		transition: query.data?.transition,
		isLoading: query.isLoading,
		statusError: query.error ? apiErrorMessage(query.error) : undefined,
	};
}

/**
 * One bounded durable row drives every client. Polling is intentionally only
 * eager while a handoff is active; idle sessions do not create background
 * traffic and the existing session CDC stream still refreshes the committed
 * mode in the workspace model.
 */
export function useSessionInterfaceTransition(
	sessionId: string | undefined,
	// undefined: session row is still resolving; null: resolved local session.
	// This prevents unresolved tabs from probing the default daemon.
	context?: SessionInterfaceContext,
) {
	const queryClient = useQueryClient();
	const hostId = typeof context === "string" ? context : undefined;
	// An explicit unresolved context must not probe the default daemon.
	const hasSessionContext = arguments.length >= 2;
	const settledRef = useRef<string>("");
	const refreshAttemptRef = useRef(0);
	const [refreshingTransition, setRefreshingTransition] = useState<{
		attempt: number;
		key: string;
	}>();
	const query = useSessionInterfaceTransitionStatusQuery(
		sessionId,
		context,
		hasSessionContext,
	);

	const start = useMutation({
		mutationKey: startInterfaceTransitionMutationKey,
		mutationFn: async ({
			targetSessionId,
			targetHostId,
			...input
		}: StartInterfaceTransitionMutationInput) => {
			const { data, error } = await clientForSessionHost(targetHostId).POST(
				"/api/v1/sessions/{sessionId}/interface-transition",
				{
					params: { path: { sessionId: targetSessionId } },
					body: input,
				},
			);
			if (error) throw error;
			return data;
		},
		onSuccess: (response, variables) => {
			// The POST response is the durable acceptance boundary. Refreshing may
			// be a no-op for an inactive query or fail transiently, but neither case
			// may turn an accepted handoff back into an available Chat composer.
			if (response?.transition) {
				queryClient.setQueryData<SessionInterfaceTransitionStatus>(
					sessionInterfaceTransitionQueryKey(variables.targetSessionId, mutationContext(variables)),
					{
						supported: true,
						targetMode: response.transition.targetMode,
						transition: response.transition,
					},
				);
			}
			const refreshes = [
				queryClient.invalidateQueries({
					queryKey: sessionInterfaceTransitionQueryKey(variables.targetSessionId, mutationContext(variables)),
				}),
			];
			return Promise.all(refreshes).catch(() => undefined);
		},
	});

	const cancel = useMutation({
		mutationKey: cancelInterfaceTransitionMutationKey,
		mutationFn: async ({ targetSessionId, targetHostId }: InterfaceTransitionMutationTarget) => {
			const { error } = await clientForSessionHost(targetHostId).DELETE(
				"/api/v1/sessions/{sessionId}/interface-transition",
				{ params: { path: { sessionId: targetSessionId } } },
			);
			if (error) throw error;
			return undefined;
		},
		onSuccess: (_data, variables) => {
			void queryClient.invalidateQueries({
				queryKey: sessionInterfaceTransitionQueryKey(variables.targetSessionId, mutationContext(variables)),
			});
		},
	});

	const acknowledgeNotice = useMutation({
		mutationKey: acknowledgeInterfaceTransitionNoticeMutationKey,
		mutationFn: async ({
			targetSessionId,
			targetHostId,
			transitionId,
		}: AcknowledgeInterfaceTransitionNoticeMutationInput) => {
			const { data, error } = await clientForSessionHost(targetHostId).PUT(
				"/api/v1/sessions/{sessionId}/interface-transition/{transitionId}/notice-acknowledgement",
				{
					params: {
						path: { sessionId: targetSessionId, transitionId },
					},
				},
			);
			if (error) throw error;
			return data;
		},
		onSuccess: (response, variables) => {
			if (!response) return;
			const localResponse = response as unknown as { transition: SessionInterfaceTransition };
			queryClient.setQueryData<SessionInterfaceTransitionStatus>(
				sessionInterfaceTransitionQueryKey(variables.targetSessionId, mutationContext(variables)),
				(current) =>
					current?.transition?.id === localResponse.transition.id
						? { ...current, transition: localResponse.transition }
						: current,
			);
		},
		onSettled: (_data, _error, variables) => {
			void queryClient.invalidateQueries({
				queryKey: sessionInterfaceTransitionQueryKey(variables.targetSessionId, mutationContext(variables)),
			});
		},
	});
	const startState = summarizeInterfaceTransitionMutations(
		useInterfaceTransitionMutations<StartInterfaceTransitionMutationInput>(
			startInterfaceTransitionMutationKey,
		),
		sessionId,
		hostId,
	);
	const cancelState = summarizeInterfaceTransitionMutations(
		useInterfaceTransitionMutations<InterfaceTransitionMutationTarget>(
			cancelInterfaceTransitionMutationKey,
		),
		sessionId,
		hostId,
	);
	const acknowledgeNoticeState = summarizeInterfaceTransitionMutations(
		useInterfaceTransitionMutations<AcknowledgeInterfaceTransitionNoticeMutationInput>(
			acknowledgeInterfaceTransitionNoticeMutationKey,
		),
		sessionId,
		hostId,
	);

	const transition = query.data?.transition;
	const transitionActive = interfaceTransitionIsActive(transition);
	const transitionID = transition?.id;
	const transitionKey =
		sessionId && transitionID ? JSON.stringify([hostId, sessionId, transitionID]) : "";
	// A completed handoff is not visually settled until the queries invalidated by
	// it have returned. In particular, switching TUI -> Chat necessarily has a
	// small interval after mode=chat commits and before the Chat controller is in
	// the registry. A snapshot fetched in that interval truthfully says "stopped",
	// but rendering it as a controller failure is a lie: the transition worker is
	// still starting the target. Keep that state distinct through the final refetch.
	const settling = Boolean(
		transitionKey &&
			!transitionActive &&
			(settledRef.current !== transitionKey ||
				refreshingTransition?.key === transitionKey),
	);
	useEffect(() => {
		if (!sessionId || !transitionKey || transitionActive) return;
		if (settledRef.current === transitionKey) return;
		settledRef.current = transitionKey;
		const attempt = ++refreshAttemptRef.current;
		setRefreshingTransition({ attempt, key: transitionKey });
		const refreshes = [
			queryClient.invalidateQueries({ queryKey: workspaceQueryKeyForHost(hostId) }),
			queryClient.invalidateQueries({ queryKey: conversationQueryKey(sessionId, hostId) }),
		];
		void Promise.all(refreshes).finally(() => {
			setRefreshingTransition((refreshing) =>
				refreshing?.key === transitionKey && refreshing.attempt === attempt
					? undefined
					: refreshing,
			);
		});
	}, [queryClient, sessionId, hostId, transitionActive, transitionKey]);
	// A local start refusal records a durable-free error. If any client then opens
	// a real transition, that newer durable row supersedes the stale refusal: the
	// switch is running or done, so the "could not switch" notice must not linger.
	const transitionCreatedAt = transition ? Date.parse(transition.createdAt) : NaN;
	const startErrorSuperseded = Boolean(
		startState.errorAt !== undefined &&
			Number.isFinite(transitionCreatedAt) &&
			transitionCreatedAt > startState.errorAt,
	);
	useEffect(() => {
		if (!startErrorSuperseded) return;
		clearInterfaceTransitionMutationState(
			queryClient,
			startInterfaceTransitionMutationKey,
			sessionId,
			hostId,
		);
	}, [queryClient, sessionId, hostId, startErrorSuperseded]);

	const refreshStatus = useCallback(
		async (): Promise<SessionInterfaceTransitionStatus | undefined> => {
			const refreshed = await query.refetch();
			if (refreshed.error) throw refreshed.error;
			return refreshed.data;
		},
		[query.refetch],
	);

	return {
		status: query.data,
		transition,
		refreshStatus,
		settling,
		isLoading: query.isLoading,
		statusError: query.error ? apiErrorMessage(query.error) : undefined,
		start: (input: StartInterfaceTransitionRequest) => {
			if (!sessionId) return Promise.reject(new Error("No session is selected."));
			return start.mutateAsync({ ...input, targetSessionId: sessionId, targetHostId: hostId });
		},
		starting: startState.isPending,
		startingPolicy: startState.pendingInput?.policy,
		startingTarget: startState.pendingInput?.targetMode,
		startError: startErrorSuperseded ? undefined : startState.error,
		resetStartError: () => {
			clearInterfaceTransitionMutationState(
				queryClient,
				startInterfaceTransitionMutationKey,
				sessionId,
				hostId,
			);
		},
		cancel: () => {
			if (!sessionId) return Promise.reject(new Error("No session is selected."));
			return cancel.mutateAsync({ targetSessionId: sessionId, targetHostId: hostId });
		},
		cancelling: cancelState.isPending,
		cancelError: cancelState.error,
		acknowledgeNotice: (transitionId: string) => {
			if (!sessionId) return Promise.reject(new Error("No session is selected."));
			return acknowledgeNotice.mutateAsync({ targetSessionId: sessionId, targetHostId: hostId, transitionId });
		},
		acknowledgingNotice: acknowledgeNoticeState.isPending,
		acknowledgeNoticeError: acknowledgeNoticeState.error,
	};
}
