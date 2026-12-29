import { useLayoutEffect, useMemo, useState } from "react";
import { HostError, StaleWrite, type PairedClient, type WriteGuard } from "./client";
import { useLive } from "./discovery";

// A missing route or explicit refusal settles this attempt. A decoding
// failure, timeout or dropped response can follow a successful command.
export function refused(error: unknown): error is HostError {
	return error instanceof HostError && !error.failure &&
		(error.unsupported || error.status >= 400 && error.status < 500 && error.status !== 408);
}

// A passive read may reuse the last verified result. After a submission,
// require a read started after that attempt before offering another one.
export function useTaskRead<T>(client: PairedClient | undefined, project: string, key: string,
	read: (api: PairedClient, signal: AbortSignal) => Promise<T>) {
	const [epoch, advance] = useState(0);
	const query = useLive(client, project, key, async (api, signal) => ({
		data: await read(api, signal), epoch,
	}), { epoch });
	return { ...query, value: query.value?.data, verified: query.verified && query.value?.epoch === epoch,
		afterAttempt: () => advance(n => n + 1) };
}

// Pin the rendered review through storage and the native request queue.
// A matching event can dirty the checks without changing the answer. Only
// repeat preflight on local refusal, never after posting to the bridge.
export function useTaskReview(client: PairedClient | undefined, project: string, key?: string) {
	const continuity = client?.continuity;
	const review = useMemo(() => ({ active: false }), [client, continuity, project, key]);
	useLayoutEffect(() => {
		review.active = !!key;
		return () => { review.active = false; };
	}, [review, key]);
	const check = async <T>(signal: AbortSignal, sessions: string[] | undefined, submit: (guard: WriteGuard) => Promise<T>) => {
		const current = () => review.active && !signal.aborted;
		for (let retry = 0; ; retry++) {
			if (!current() || !client?.writable || client.continuity !== continuity) throw new StaleWrite("task");
			const guard = client.guard(project, sessions);
			try {
				if (!guard.current()) throw new HostError("task", 403);
				return await submit({ ...guard, current: () => current() && guard.current() });
			} catch (error) {
				if (!(error instanceof StaleWrite) || retry >= 2) throw error;
			} finally {
				guard.dispose();
			}
		}
	};
	return check;
}
