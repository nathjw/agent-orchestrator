import createClient from "openapi-fetch";
import type { paths } from "../../api/schema";
import type { DaemonStatus } from "../../shared/daemon-status";
import { withNormalizedApiErrors } from "./api-client-errors";

let runtimeApiBaseUrl: string | null = null;

const baseUrlListeners = new Set<() => void>();

export function getApiBaseUrl(): string {
	return runtimeApiBaseUrl ?? "";
}

// Chromium allows six HTTP/1.1 connections per host, and every EventSource
// holds one for its whole life. The renderer keeps three to five streams open
// on the daemon, which left two or three connections for every other request,
// so one slow request queued the rest (Settings among them). A *.localhost name
// resolves to loopback in Chromium but is a separate host, so streams opened on
// it get their own connections. Only the loopback daemon address is remapped.
//
// Chromium resolves a *.localhost name to ::1 first, and the daemon's main
// listener is 127.0.0.1, so another process on [::1] at the daemon's port (or
// on a dual-stack ::) would receive these streams. The name is used only while
// the daemon reports that it serves [::1] at its port too (ipv6Loopback in its
// status); otherwise streams stay on 127.0.0.1.
const eventStreamHostname = "ao-events.localhost";
let daemonServesIPv6Loopback = false;

/** The base URL a daemon EventSource connects to; see eventStreamHostname. */
export function eventStreamBaseUrl(baseUrl: string, ipv6Loopback = daemonServesIPv6Loopback): string {
	try {
		const url = new URL(baseUrl);
		if (!ipv6Loopback || url.hostname !== "127.0.0.1") return baseUrl.replace(/\/+$/, "");
		url.hostname = eventStreamHostname;
		return url.href.replace(/\/+$/, "");
	} catch {
		return baseUrl.replace(/\/+$/, "");
	}
}

export function hasTrustedApiBaseUrl(): boolean {
	return runtimeApiBaseUrl !== null;
}

/**
 * Subscribe to base-URL changes (useSyncExternalStore-compatible). Long-lived
 * connections bound to a specific port — the terminal mux WebSocket, the SSE
 * stream — use this to rebind when the daemon comes back on a different port.
 */
export function subscribeApiBaseUrl(listener: () => void): () => void {
	baseUrlListeners.add(listener);
	return () => {
		baseUrlListeners.delete(listener);
	};
}

export function setApiBaseUrl(nextBaseUrl: string | null): void {
	const normalized = (nextBaseUrl ?? null)?.replace(/\/+$/, "") ?? null;
	if (normalized === runtimeApiBaseUrl) return;
	runtimeApiBaseUrl = normalized;
	baseUrlListeners.forEach((listener) => listener());
}

// Event-stream helpers only use the alternate loopback hostname when the
// supplied connection status explicitly confirms IPv6 loopback support.
export function setApiDaemonStatus(nextStatus: DaemonStatus): void {
	daemonServesIPv6Loopback = nextStatus.state === "ready" && nextStatus.ipv6Loopback === true;
}

// Agent prompts name the user's time zone. The daemon may run on a remote host
// in another zone, so the app reports its own. Only writes carry it: spawns are
// POSTs, and a custom header on GETs would add a CORS preflight per polled URL.
export const CLIENT_TIME_ZONE_HEADER = "X-AO-Client-Time-Zone";
let clientTimeZone: { value: string; at: number } | undefined;
function currentTimeZone(): string {
	const now = Date.now();
	if (!clientTimeZone || now - clientTimeZone.at > 60_000) {
		let value = "";
		try { value = Intl.DateTimeFormat().resolvedOptions().timeZone ?? ""; } catch { /* unsupported */ }
		clientTimeZone = { value, at: now };
	}
	return clientTimeZone.value;
}
export function tagClientTimeZone(input: Request): void {
	if (input.method === "GET" || input.method === "HEAD" || input.method === "OPTIONS") return;
	const zone = currentTimeZone();
	if (!zone || input.headers.has(CLIENT_TIME_ZONE_HEADER)) return;
	try { input.headers.set(CLIENT_TIME_ZONE_HEADER, zone); } catch { /* immutable headers: send without it */ }
}

// Fetch from a connected daemon while preserving request errors and responses.
export async function daemonFetch(input: Request): Promise<Response> {
	tagClientTimeZone(input);
	return fetch(input);
}

// Shared views may render before a host is selected. Fail closed instead of
// routing an unqualified request to a local daemon or the renderer origin.
export const apiClient = withNormalizedApiErrors(createClient<paths>({
	baseUrl: "http://unselected-host.invalid",
	fetch: async () => Response.json({
		code: "LOCAL_EXECUTION_DISABLED",
		message: "Choose a connected remote host. This desktop has no local daemon.",
	}, { status: 503 }),
}));

/**
 * Human-readable message from an openapi-fetch `error` value. The daemon's
 * error body is `{ error, code, message, requestId }` (backend apierr) — a
 * plain object, so `String(error)` renders "[object Object]". Falls back
 * through Error instances and strings.
 */
export function apiErrorCode(error: unknown): string | undefined {
	if (typeof error === "object" && error !== null) {
		const body = error as { code?: unknown };
		if (typeof body.code === "string" && body.code !== "") return body.code;
	}
	return undefined;
}

/** Structured recovery metadata from the daemon's stable error envelope. */
export function apiErrorDetails(error: unknown): Record<string, unknown> | undefined {
	if (typeof error !== "object" || error === null) return undefined;
	const details = (error as { details?: unknown }).details;
	return typeof details === "object" && details !== null && !Array.isArray(details)
		? (details as Record<string, unknown>)
		: undefined;
}

/** Correlation id from the daemon's stable error envelope. */
export function apiErrorRequestId(error: unknown): string | undefined {
	if (typeof error === "object" && error !== null) {
		const body = error as { requestId?: unknown };
		if (typeof body.requestId === "string" && body.requestId !== "") return body.requestId;
	}
	return undefined;
}

export function apiErrorMessage(error: unknown, fallback = "Request failed"): string {
	if (error instanceof Error) return error.message;
	if (typeof error === "string" && error !== "") return error;
	if (typeof error === "object" && error !== null) {
		const body = error as { code?: unknown; message?: unknown; error?: unknown };
		if (typeof body.error === "object" && body.error !== null) {
			return apiErrorMessage(body.error, fallback);
		}
		if (typeof body.message === "string" && body.message !== "") {
			return body.message;
		}
		if (typeof body.error === "string" && body.error !== "") return body.error;
	}
	return fallback;
}
