import { MAX_HTML_ARTIFACT_BYTES } from "../shared/html-artifact";
import { remoteRenderPath, REMOTE_RENDER_CSP, type RemoteRenderResource } from "./render-resource";
import {
	createServer,
	request as httpRequest,
	type IncomingHttpHeaders,
	type IncomingMessage,
	type OutgoingHttpHeaders,
	type Server,
} from "node:http";
import {
	connect as http2Connect,
	constants as http2Constants,
	createSecureServer,
	type ClientHttp2Session,
	type Http2ServerRequest,
} from "node:http2";
import { request as httpsRequest } from "node:https";
import { connect as netConnect, isIP, type AddressInfo, type Socket } from "node:net";
import type { Readable, Writable } from "node:stream";
import { connect as tlsConnect, type TLSSocket } from "node:tls";
import { createHmac, randomBytes, timingSafeEqual } from "node:crypto";
import path from "node:path";
import type { Duplex } from "node:stream";
import { WebSocket, createWebSocketStream } from "ws";
import { HOP_BY_HOP_HEADERS, listenOnStablePort } from "./preview-proxy-utils";
import { previewCertificate } from "./preview-certificate";
import { IncompatibleRemoteVersionError, readRemoteIdentity } from "./remote-request";
import type { RemoteEntry } from "./remotes-store";

// Loopback proxy fronting one remote AO daemon. It exists because the renderer
// cannot authenticate to a remote daemon itself: EventSource and WebSocket
// cannot set an Authorization header, and app://renderer has no CORS standing
// there. The proxy holds the credential in main-process memory, injects it on
// every forwarded request, and answers CORS for the renderer origin locally.
//
// Loopback is ambient authority everywhere in AO, but this socket fronts a
// DIFFERENT machine — so every request must carry a 128-bit token in the URL
// path (the one place EventSource and WebSocket can both put it). The token is
// stripped before forwarding: the remote daemon and its logs never see it.
export type ActiveProxy = {
	base: string;
	renderUrl?: (sessionId: string, resource: RemoteRenderResource) => string;
	isRenderUrl?: (url: string) => boolean;
	listeningAddress?: string;
	previewUrl: (sessionId: string, sourceUrl: string) => string;
	/** A preview's address for a browser outside AO; any other URL unchanged. */
	externalUrl: (url: string) => string;
	close: () => Promise<void>;
};

type PreviewTarget = { sessionId: string; kind: "static" | "artifact" | "render"; entry: string; entityTag?: string };

// What both loopback servers hand the shared handler: HTTP/1.1 requests from
// the plain server, and HTTP/1.1 or HTTP/2 ones from the TLS server.
type ProxyRequest = Readable & { headers: IncomingHttpHeaders; url?: string; method?: string };
type ProxyResponse = Writable & {
	headersSent: boolean;
	writableFinished: boolean;
	writeHead(status: number, headers?: OutgoingHttpHeaders): unknown;
	flushHeaders?: () => void;
};

function unavailablePage(res: ProxyResponse) {
	if (res.headersSent || res.destroyed) return;
	res.writeHead(409, { "content-type": "text/plain", "cache-control": "no-store", "content-security-policy": REMOTE_RENDER_CSP });
	res.end("Page unavailable. Reopen the artifact to try again.");
}

// Without a declared length, withhold the entire document until it fits.
// Even the first chunk could contain a script that Chromium would execute.
async function sendBoundedPage(res: ProxyResponse, headers: OutgoingHttpHeaders, body: Readable, cutOff?: () => boolean) {
	const chunks: Buffer[] = [];
	let size = 0;
	try {
		for await (const chunk of body) {
			size += chunk.length;
			if (size > MAX_HTML_ARTIFACT_BYTES) return unavailablePage(res);
			chunks.push(chunk);
		}
		if (cutOff?.()) return unavailablePage(res);
	} catch {
		return unavailablePage(res);
	}
	if (res.destroyed || res.headersSent) return;
	res.writeHead(200, { ...headers, "content-length": size });
	for (const chunk of chunks) res.write(chunk);
	res.end();
}

// The HTTP/2 session could not carry this host's requests (no HTTP/2 on the
// host or an intermediary, or the session failed); HTTP/1.1 takes over.
class UpstreamHttp2Unavailable extends Error {}

// fetch found no host to ask who it is (no connection, or no answer in time),
// which does not make it another host. Anything that did answer (a redirect, a
// TLS certificate) stays an identity failure.
const UNREACHABLE_CODES = new Set(["ECONNREFUSED", "ECONNRESET", "EHOSTDOWN", "EHOSTUNREACH", "ENETDOWN", "ENETUNREACH", "ETIMEDOUT", "ENOTFOUND", "EAI_AGAIN", "UND_ERR_SOCKET", "UND_ERR_CONNECT_TIMEOUT"]);
const unreachable = (error: unknown): boolean =>
	(error as Error | undefined)?.name === "TimeoutError" ||
	(error instanceof TypeError && UNREACHABLE_CODES.has(String((error.cause as { code?: unknown } | undefined)?.code)));

// fetch says only "fetch failed"; its cause says what failed.
const failureText = (error: Error): string => {
	const cause = error.cause;
	return cause instanceof Error ? `${error.message}: ${(cause as { code?: string }).code ?? cause.message}` : error.message;
};

// A WebSocket as a stream to carry HTTP/2. Once a reset (sleep, a network
// change) has destroyed the WebSocket's connection, ws never finishes ending
// the stream: its end waits for a "finish" the TCP socket will not emit. A
// session would then write into that half-closed stream, which Node fails with
// an uncaught ERR_INTERNAL_ASSERTION. So the stream goes once it has handed on
// all it read (it ends only after the WebSocket closed): nothing more can
// arrive, and nothing can be sent over a closed WebSocket.
export function webSocketTunnelStream(socket: WebSocket): Duplex {
	const stream = createWebSocketStream(socket);
	stream.once("end", () => stream.destroy());
	return stream;
}

// Cloudflare quick tunnels answer 429 past 200 requests in flight.
const MAX_PENDING_UPSTREAM_STREAMS = 100;
// Preview requests stop this far short of it: a dev server that leaves its
// requests hanging (the daemon sets them no deadline) must not take every
// slot the renderer's own requests need.
const RENDERER_STREAM_HEADROOM = 20;
const HTTP2_RETRY_MS = 60_000;
const UPSTREAM_STREAM_WINDOW = 4 << 20;
const UPSTREAM_SESSION_WINDOW = 32 << 20;
// How long opening an upstream session may take (connect, TLS, the tunnel's
// handshake, the identity probe), and how often a live session is pinged.
const UPSTREAM_TIMING = { openMs: 5_000, pingMs: 10_000 };

export function previewHostForSession(id: string, label = "ao-preview"): string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz234567";
	let bits = 0;
	let value = 0;
	let encoded = "";
	for (const byte of Buffer.from(id, "utf8")) {
		value = (value << 8) | byte;
		bits += 8;
		while (bits >= 5) {
			encoded += alphabet[(value >>> (bits -= 5)) & 31];
		}
	}
	if (bits) encoded += alphabet[(value << (5 - bits)) & 31];
	return `${label}.${encoded.match(/.{1,50}/g)?.join(".")}.localhost`;
}

function previewAssetPath(entry: string, requested: string): string {
	const file = path.posix.normalize(entry).replace(/^\/+/, "");
	const clean = path.posix.normalize(requested).replace(/^\/+/, "");
	if (!clean) return file;
	const root = path.posix.dirname(file);
	if (root === ".") return clean;
	if (clean === root) return file;
	return path.posix.join(root, clean.startsWith(`${root}/`) ? clean.slice(root.length + 1) : clean);
}

const RENDERER_ORIGIN = "app://renderer";
// Hop-by-hop or wrong-machine headers that must not transit the proxy.
const STRIP_REQUEST_HEADERS = [
	"host",
	"origin",
	"proxy-authorization",
	"x-ao-preview-app-authorization",
	"x-ao-preview-app-origin",
	"x-ao-expected-host-id",
	...HOP_BY_HOP_HEADERS,
];

// Nothing in this file may log a secret. Not the connection password, not the
// proxy token, and not `req.url` (its first segment IS the token) — only the
// post-strip path, and the upstream address, which is a machine on the user's
// own network named in their own console. That is the whole point: "the app
// can't reach my host" had no answer anywhere before this.
function log(message: string): void {
	console.log(`[remote-proxy] ${message}`);
}

function warn(message: string): void {
	console.warn(`[remote-proxy] ${message}`);
}

function safeLogPath(path: string, previewKind?: PreviewTarget["kind"]): string {
	return previewKind ? `preview/${previewKind}` : path.split("?", 1)[0];
}

function equalsToken(candidate: string, token: string): boolean {
	// Constant-time: the token is the only thing standing between a local
	// process and another machine's daemon, so don't leak it a byte at a time.
	const a = Buffer.from(candidate);
	const b = Buffer.from(token);
	return a.length === b.length && timingSafeEqual(a, b);
}

export async function startRemoteProxy(entry: RemoteEntry, rendererOrigin = RENDERER_ORIGIN, timing = UPSTREAM_TIMING): Promise<ActiveProxy> {
	const token = randomBytes(16).toString("hex");
	const corsHeaders: Record<string, string> = {
		"access-control-allow-origin": rendererOrigin,
		"access-control-allow-methods": "GET, POST, PUT, PATCH, DELETE, OPTIONS",
		vary: "origin",
	};
	const upstream = new URL(entry.url.includes("://") ? entry.url : `http://${entry.url}`);
	if (!["http:", "https:"].includes(upstream.protocol) || upstream.username || upstream.password)
		throw new Error("remote host must use an HTTP(S) URL without embedded credentials");
	const secure = upstream.protocol === "https:";
	// A preview's origin is stable per host, session and kind, and unguessable
	// without the host's password: a dev-server restart or a reconnect keeps
	// the app's cookies and storage (a random origin per start logged you out).
	const originKey = entry.password || randomBytes(32).toString("hex");
	const originMac = (subject: string) => createHmac("sha256", originKey).update(`${upstream.host}\n${subject}`).digest();
	const upstreamPort = Number(upstream.port || (secure ? 443 : 80));
	const hostname = upstream.hostname.replace(/^\[|\]$/g, "");
	// An https host must be spoken to over TLS. Forwarding it as cleartext puts
	// the connection password on the wire in the clear — and the address bar
	// already accepts https:// (AddRemoteHostDialog), so this is reachable by
	// typing a Tailscale Serve or reverse-proxy URL.
	const upstreamRequest = secure ? httpsRequest : httpRequest;
	const dialUpstream = (onReady: () => void): Socket =>
		secure
			? tlsConnect(upstreamPort, hostname, { servername: isIP(hostname) ? undefined : hostname }, onReady)
			: netConnect(upstreamPort, hostname, onReady);
	// A host may be a daemon behind a reverse proxy at a path ("http://box/ao").
	// The renderer's base is the proxy's own root, so the upstream prefix has to
	// be restored here — without it every forwarded request, credential and all,
	// lands on whatever else that vhost serves at /api/v1.
	const prefix = upstream.pathname.replace(/\/+$/, "");
	const server: Server = createServer();
	const previewHosts = new Map<string, PreviewTarget>(); // by hostname: see previewPath
	const renderHosts = new Map<string,string>();
	const artifactHosts = new Map<string, { host: string; sourceHref: string }>();
	const previewSessions = new Map<string, { host: string; sourceUrl: string; sourceHref: string; url: string }>();
	const tunnels = new Set<() => void>();
	// Allow slow uploads; SSE response timeouts are disabled on the upstream request below.
	server.requestTimeout = 0;

	const stripToken = (rawUrl: string | undefined): string | null => {
		if (!rawUrl || !rawUrl.startsWith("/")) return null;
		const slash = rawUrl.indexOf("/", 1);
		const first = slash === -1 ? rawUrl.slice(1) : rawUrl.slice(1, slash);
		if (!equalsToken(first, token)) return null;
		return prefix + (slash === -1 ? "/" : rawUrl.slice(slash));
	};

	const previewPath = (rawHost: string | undefined, rawUrl: string | undefined, method: string | undefined): { path: string; kind: PreviewTarget["kind"] } | null => {
		if (!rawHost || !rawUrl?.startsWith("/")) return null;
		// By hostname, whatever the port: the plain server answers a preview too,
		// at the address a browser outside AO opens (externalUrl).
		const target = previewHosts.get(rawHost.toLowerCase().replace(/:\d+$/, ""));
		if (!target) return null;
		if (method !== "GET" && method !== "HEAD") return null;
		// The target is a path: "//x" names no host, and must not throw as one.
		const parsed = new URL(`http://localhost${rawUrl}`);
		const asset = target.kind === "static" ? previewAssetPath(target.entry, parsed.pathname) : parsed.pathname.replace(/^\/+/, "");
		if (target.kind === "render") {
			if (parsed.pathname !== "/" || parsed.search) return null;
			return { path: prefix + target.entry, kind: target.kind };
		}
		if (target.kind === "artifact") {
			const query = new URLSearchParams(parsed.search);
			query.set("source", "artifact");
			return { path: `${prefix}/api/v1/sessions/${encodeURIComponent(target.sessionId)}/preview/files/${asset}?${query}`, kind: target.kind };
		}
		const route = "files";
		return { path: `${prefix}/api/v1/sessions/${encodeURIComponent(target.sessionId)}/preview/${route}/${asset}${parsed.search}`, kind: target.kind };
	};

	const forwardHeaders = (incoming: IncomingHttpHeaders, previewKind?: PreviewTarget["kind"]): OutgoingHttpHeaders => {
		const out: OutgoingHttpHeaders = {};
		for (const [name, value] of Object.entries(incoming)) {
			// HTTP/2 pseudo-headers (":authority", ":path") are not forwardable headers.
			if (!name.startsWith(":") && !STRIP_REQUEST_HEADERS.includes(name.toLowerCase())) out[name] = value;
		}
		if (previewKind === undefined) {
			delete out["sec-fetch-site"];
			delete out["sec-fetch-mode"];
			delete out["sec-fetch-dest"];
		}
		// The document budget applies to the bytes Chromium interprets.
		if (previewKind === "render") out["accept-encoding"] = "identity";
		out.host = upstream.host;
		out.authorization = `Bearer ${entry.password}`;
		if (entry.hostId) out["x-ao-expected-host-id"] = entry.hostId;
		return out;
	};

	// A token authenticates the local native client, not arbitrary pages that
	// happen to learn its URL. Check before stripping Origin/injecting auth.
	// Only sandboxed render-document GET/HEAD navigations may omit Origin.
	const validControlOrigin = (req: { headers: IncomingHttpHeaders; method?: string; url?: string }): boolean =>
		req.headers.origin === undefined
			? req.headers["sec-fetch-site"] === undefined || (
				(req.method === "GET" || req.method === "HEAD") &&
				/^\/api\/v1\/sessions\/[^/]+\/renders\/[^/?]+(?:\?.*)?$/.test((stripToken(req.url) ?? "").slice(prefix.length))
			)
			: req.headers.origin === rendererOrigin;

	// Addresses can be reassigned while the desktop stays open. Check before
	// HTTP/1.1 requests and WebSockets carry the credential, not only when the
	// proxy is first created. Requests that arrive together share one probe.
	let identityProbe: Promise<void> | null = null;
	const verifyUpstream = (): Promise<void> => {
		if (!entry.hostId) return Promise.resolve();
		identityProbe ??= readRemoteIdentity(entry)
			.then((actual) => {
				if (actual !== entry.hostId) throw new Error("remote host identity changed");
			})
			.finally(() => {
				identityProbe = null;
			});
		return identityProbe;
	};

	// Requests go to the host over one multiplexed HTTP/2 session when it can
	// carry them. A preview's hundreds of module requests then share one
	// connection instead of each paying a round trip for its own identity probe.
	// The session proves the host's identity on itself before it carries the
	// credential, so the proof covers every request it carries. A host or
	// intermediary without HTTP/2 gets HTTP/1.1 for a minute, then a retry.
	let upstreamSession: Promise<ClientHttp2Session> | null = null;
	let http2RetryAt = 0;
	// Set by close(), which destroys only the session it finds: no request may
	// open one after it.
	let closing = false;
	// Over HTTPS the session rides inside one WebSocket to the host's tunnel
	// (backend lan_tunnel.go): a Cloudflare quick tunnel answers 429 past 200
	// plain requests in flight and holds back small streamed writes, but
	// carries a WebSocket unchanged. A host without the tunnel gets plain
	// HTTP/2. On a LAN address plain HTTP/2 is already direct.
	let tunnelRetryAt = secure ? 0 : Number.POSITIVE_INFINITY;
	const openTunnel = async (): Promise<Duplex> => {
		// The upgrade itself carries the credential: prove the host first, as
		// HTTP/1.1 requests do.
		await verifyUpstream();
		const socket = new WebSocket(`wss://${upstream.host}${prefix}/api/v1/tunnel`, {
			headers: { authorization: `Bearer ${entry.password}`, ...(entry.hostId ? { "x-ao-expected-host-id": entry.hostId } : {}) },
			perMessageDeflate: false,
			// An upgrade nobody answers would hold every request waiting on this session.
			handshakeTimeout: timing.openMs,
			...(isIP(hostname) ? {} : { servername: hostname }),
		});
		// Wrap before "open": the host's first HTTP/2 frame can arrive with it.
		const stream = webSocketTunnelStream(socket);
		// Unless this side ended or destroyed the stream first, the host or the
		// network closed it under a live session: 1006 is a reset. (A host's
		// GOAWAY with nothing in flight has this side end it, losing nothing.)
		socket.once("close", (code: number) => {
			if (!stream.writableEnded && !stream.destroyed) warn(`upstream ${upstream.host} tunnel WebSocket closed with code ${code}`);
		});
		// The stream re-emits socket errors. Before "open" they are the upgrade's,
		// reported below; after, the session sees the close and is replaced.
		// Unheard, either would crash the main process.
		stream.on("error", () => undefined);
		try {
			await new Promise<void>((resolve, reject) => {
				socket.once("open", () => resolve());
				socket.once("error", (error: Error) => reject(new UpstreamHttp2Unavailable(`tunnel: ${error.message}`)));
			});
		} catch (error) {
			stream.destroy();
			throw error;
		}
		return stream;
	};
	// The tunnel ends at the daemon's own handler, past any reverse proxy, so a
	// path sent inside it drops the prefix that proxy serves the daemon at
	// (every path starts with it). Over any other connection the prefix stays.
	const tunneled = new WeakSet<ClientHttp2Session>();
	const sessionPath = (session: ClientHttp2Session, path: string): string =>
		tunneled.has(session) ? path.slice(prefix.length) : path;
	const getOverSession = (session: ClientHttp2Session, href: string): Promise<Response> =>
		new Promise((resolve, reject) => {
			const url = new URL(href);
			const stream = session.request({ ":method": "GET", ":path": sessionPath(session, `${url.pathname}${url.search}`), ":authority": upstream.host }, { endStream: true });
			stream.setTimeout(5_000, () => stream.close(http2Constants.NGHTTP2_CANCEL));
			const chunks: Buffer[] = [];
			let status = 0;
			stream.on("response", (headers) => {
				status = Number(headers[":status"]);
			});
			stream.on("data", (chunk: Buffer) => chunks.push(chunk));
			stream.on("end", () => {
				try {
					resolve(new Response(Buffer.concat(chunks), { status }));
				} catch (error) {
					// No status, or one that can't carry a body (204, 304).
					reject(new UpstreamHttp2Unavailable((error as Error).message));
				}
			});
			stream.on("error", (error: Error) => reject(new UpstreamHttp2Unavailable(error.message)));
			stream.on("close", () => reject(new UpstreamHttp2Unavailable("session closed")));
		});
	// A path can go silent without a FIN or RST (a VPN or network change), and
	// the session would then carry every request into nothing. A ping still
	// unanswered when the next is due, with nothing else heard from the host in
	// between, retires it: its streams fail, and the next request opens a fresh
	// session. Anything else counts because a ping waits behind the data already
	// on the wire: over a slow link the host's window updates for an upload (or
	// the download itself) come back long before the ping's answer.
	const keepAlive = (session: ClientHttp2Session): void => {
		let awaitingPong = false;
		// Only the socket's byte count: reading from the socket is the session's alone.
		let received = 0;
		const timer = setInterval(() => {
			if (session.destroyed) return;
			const quiet = session.socket.bytesRead === received;
			received = session.socket.bytesRead;
			if (awaitingPong && quiet) return void session.destroy(new Error("upstream stopped answering pings"));
			if (!awaitingPong) awaitingPong = session.ping(() => { awaitingPong = false; });
		}, timing.pingMs);
		timer.unref();
		session.once("close", () => clearInterval(timer));
	};
	const openUpstreamSession = (tunnel?: Duplex): Promise<ClientHttp2Session> => {
		// Node's default 64 KiB receive window would cap a preview at 64 KiB per
		// round trip; a few hundred modules need megabytes in flight.
		const session = http2Connect(`${upstream.protocol}//${upstream.host}`, {
			settings: { initialWindowSize: UPSTREAM_STREAM_WINDOW },
			...(tunnel ? { createConnection: () => tunnel } : {}),
			...(secure && !isIP(hostname) ? { servername: hostname } : {}),
		});
		if (tunnel) tunneled.add(session);
		let deadline: ReturnType<typeof setTimeout> | undefined;
		const opened = Promise.race([
			new Promise<ClientHttp2Session>((resolve, reject) => {
				session.once("connect", () => {
					session.setLocalWindowSize(UPSTREAM_SESSION_WINDOW);
					keepAlive(session);
					resolve(session);
				});
				session.on("error", (error: Error) => reject(new UpstreamHttp2Unavailable(error.message)));
				session.once("close", () => reject(new UpstreamHttp2Unavailable("session closed")));
			}).then(async (connected) => {
				// Always one unauthenticated probe: it also proves the session works.
				const identityPath = `${upstream.origin}${prefix}/api/v1/identity`;
				if (!entry.hostId) {
					await getOverSession(connected, identityPath);
					return connected;
				}
				const actual = await readRemoteIdentity({ url: `${upstream.origin}${prefix}` }, (url) => getOverSession(connected, String(url)));
				if (actual !== entry.hostId) throw new Error("remote host identity changed");
				return connected;
			}),
			// Every request waits on this session: an address that never answers
			// (a peer gone offline drops packets) would hold them all for the OS
			// connect timeout.
			new Promise<never>((_, reject) => {
				deadline = setTimeout(() => reject(new UpstreamHttp2Unavailable("session open timed out")), timing.openMs);
				deadline.unref();
			}),
		]).finally(() => clearTimeout(deadline));
		opened.catch(() => session.destroy());
		return opened;
	};
	// The verified session for the next request, or null to use HTTP/1.1.
	const openPreferredSession = async (): Promise<ClientHttp2Session> => {
		if (Date.now() >= tunnelRetryAt) {
			try {
				return await openUpstreamSession(await openTunnel());
			} catch (error) {
				if (!(error instanceof UpstreamHttp2Unavailable)) throw error;
				tunnelRetryAt = Date.now() + HTTP2_RETRY_MS;
			}
		}
		return openUpstreamSession();
	};
	// A retry (fallBack false) goes the moment its session died, often to a host
	// still restarting: that refusal says nothing about the host's HTTP/2.
	const sessionForRequest = async (fallBack: boolean): Promise<ClientHttp2Session | null> => {
		// A session that closed or received GOAWAY since it was cached is
		// replaced once; a second failure in a row falls back to HTTP/1.1.
		for (let attempt = 0; attempt < 2 && Date.now() >= http2RetryAt; attempt++) {
			if (closing) throw new Error("remote proxy closed");
			const pending = (upstreamSession ??= openPreferredSession());
			try {
				const session = await pending;
				if (!session.closed && !session.destroyed) return session;
			} catch (error) {
				if (upstreamSession === pending) upstreamSession = null;
				if (!(error instanceof UpstreamHttp2Unavailable)) throw error;
				if (fallBack) http2RetryAt = Date.now() + HTTP2_RETRY_MS;
				return null;
			}
			if (upstreamSession === pending) upstreamSession = null;
		}
		return null;
	};
	// Bounds requests waiting for their response headers, not open streams, so
	// long-lived event streams never starve new requests. A preview request
	// waits once RENDERER_STREAM_HEADROOM slots are all that is left.
	let pendingStreams = 0;
	const streamWaiters = new Set<{ preview: boolean; start: () => void }>();
	const streamLimit = (preview: boolean): number => MAX_PENDING_UPSTREAM_STREAMS - (preview ? RENDERER_STREAM_HEADROOM : 0);
	// Resolves false, holding no slot, when the client leaves while it waits.
	const acquireStream = (preview: boolean, res: ProxyResponse): Promise<boolean> => {
		if (pendingStreams < streamLimit(preview)) {
			pendingStreams++;
			return Promise.resolve(true);
		}
		return new Promise((resolve) => {
			const leave = () => {
				streamWaiters.delete(waiter);
				resolve(false);
			};
			const waiter = { preview, start: () => { res.off("close", leave); resolve(true); } };
			streamWaiters.add(waiter);
			res.once("close", leave);
		});
	};
	const releaseStream = (): void => {
		pendingStreams--;
		for (const waiter of streamWaiters) {
			if (pendingStreams >= streamLimit(waiter.preview)) continue;
			streamWaiters.delete(waiter);
			pendingStreams++;
			waiter.start();
			return;
		}
	};

	const answerIdentityFailure = (res: ProxyResponse, error: unknown, method: string | undefined, path: string, kind?: PreviewTarget["kind"]): void => {
		warn(`upstream ${upstream.host} identity check failed on ${method} ${safeLogPath(path, kind)} (${failureText(error as Error)})`);
		const incompatible = error instanceof IncompatibleRemoteVersionError;
		res.writeHead(incompatible ? 426 : 502, { "content-type": "application/json", ...corsHeaders });
		res.end(incompatible
			? JSON.stringify({ error: "incompatible", code: "HOST_API_INCOMPATIBLE", message: (error as Error).message })
			: '{"error":"remote host identity not verified","code":"HOST_IDENTITY_UNVERIFIED","message":"remote host identity not verified"}');
	};

	const answerUpstreamFailure = (res: ProxyResponse, error: Error, method: string | undefined, path: string, kind?: PreviewTarget["kind"]): void => {
		warn(`upstream ${upstream.host} failed on ${method} ${safeLogPath(path, kind)} (${failureText(error)}); answering 502`);
		if (res.headersSent) {
			// With an error, as in relayResponse.
			res.destroy(error);
			return;
		}
		res.writeHead(502, {
			"content-type": "application/json",
			...corsHeaders,
		});
		res.end('{"error":"remote daemon unreachable","code":"UPSTREAM_UNAVAILABLE","message":"remote daemon unreachable"}');
	};

	const relayResponse = (
		res: ProxyResponse,
		status: number,
		upstreamHeaders: IncomingHttpHeaders,
		body: Readable,
		req: ProxyRequest,
		path: string,
		kind?: PreviewTarget["kind"],
		// For an HTTP/2 body: whether its stream was cut off rather than finished.
		cutOff?: () => boolean,
	): void => {
		const method = req.method;
		if (kind === "render") {
			// A file may have been replaced or pruned since the availability check.
			// Never promote an error body or redirect to an executable document.
			const host = req.headers.host ?? (req as Http2ServerRequest).authority;
			const expected = previewHosts.get(host.toLowerCase().replace(/:\d+$/, ""))?.entityTag;
			const encoding = upstreamHeaders["content-encoding"];
			const length = upstreamHeaders["content-length"];
			if (status !== 200 || (expected && upstreamHeaders.etag !== expected)
				|| (encoding !== undefined && encoding.toLowerCase() !== "identity")
				|| (length !== undefined && (!/^\d+$/.test(length) || Number(length) > MAX_HTML_ARTIFACT_BYTES))) {
				body.destroy();
				return unavailablePage(res);
			}
		}
		// HTTP/2 carries only 200-599 as a final status: writeHead would throw on
		// the rest (a dev server's 999, say), so those are the host's failure.
		if (!(status >= 200 && status <= 599)) {
			body.resume();
			answerUpstreamFailure(res, new Error(`invalid status ${status}`), method, path, kind);
			return;
		}
		let dropped = false;
		const closeDroppedStream = () => {
			if (dropped) return;
			dropped = true;
			warn(`upstream ${upstream.host} stream ended on ${method} ${safeLogPath(path, kind)}`);
			// Destroyed without an error, an HTTP/2 response resets its stream with
			// NO_ERROR, which a browser takes as a complete body.
			res.destroy(new Error("upstream stream ended"));
		};
		body.on("aborted", closeDroppedStream);
		body.on("error", closeDroppedStream);
		const headers: OutgoingHttpHeaders = {};
		for (const [name, value] of Object.entries(upstreamHeaders)) {
			if (!name.startsWith(":") && !HOP_BY_HOP_HEADERS.includes(name)) headers[name] = value;
		}
		// The host confines API documents with this final CSP policy.
		// Only our separately routed preview origins can shed that API-origin
		// sandbox. Keep every upstream app policy, including its own sandbox.
		if (kind !== undefined && kind !== "render" && upstreamHeaders["x-ao-preview-api-sandbox"] === "1") {
			const policy = headers["content-security-policy"];
			const sandbox = "sandbox allow-scripts allow-forms";
			if (typeof policy === "string") {
				if (policy === sandbox) delete headers["content-security-policy"];
				else if (policy.endsWith(`, ${sandbox}`)) headers["content-security-policy"] = policy.slice(0, -sandbox.length - 2);
			}
		}
		if (kind === "render") {
			headers["content-security-policy"] = REMOTE_RENDER_CSP;
			// CSP connect-src does not govern WebRTC or speculative connections.
			headers["connection-allowlist"] = "()";
			headers["x-dns-prefetch-control"] = "off";
			headers["referrer-policy"] = "no-referrer";
			headers["cache-control"] = "no-store";
			headers["content-type"] = "text/html; charset=utf-8";
			delete headers["content-disposition"];
		}
		delete headers["x-ao-preview-api-sandbox"];
		// Source paging validates the authenticated file response's byte range.
		// Expose only that metadata, retaining the host's existing exposed headers.
		if (kind === undefined && headers["content-range"] !== undefined) {
			headers["access-control-expose-headers"] = [headers["access-control-expose-headers"], "Content-Range"].filter(Boolean).join(", ");
		}
		// CORS adds an Origin variant; it must not replace the host's encoding
		// (or other) variants, including on cache revalidation responses.
		const vary = (Array.isArray(headers.vary) ? headers.vary.join(", ") : String(headers.vary ?? ""))
			.split(",").map((value) => value.trim()).filter(Boolean);
		if (!vary.some((value) => value === "*" || value.toLowerCase() === "origin")) vary.push("origin");
		Object.assign(headers, corsHeaders, { vary: vary.join(", ") });
		if (kind !== undefined) delete headers["set-cookie"];
		if (kind === "render" && method !== "HEAD" && headers["content-length"] === undefined) {
			void sendBoundedPage(res, headers, body, cutOff);
			return;
		}
		res.writeHead(status, headers);
		// Node holds the header block until the first body byte or an explicit
		// flush. An SSE upstream (GET /api/v1/events) can go arbitrarily long
		// before its first byte, so without this the client's EventSource sits
		// in CONNECTING forever — flush headers on their own, then pipe.
		// (An HTTP/2 response sends its headers in writeHead.)
		res.flushHeaders?.();
		// pipe streams SSE chunk-by-chunk once headers are already on the wire.
		if (!cutOff) {
			body.pipe(res);
			return;
		}
		// An HTTP/2 stream cut off by its session (the host restarted, the
		// tunnel closed) just ends, with no "aborted" or "error". Ending the
		// response then would hand the browser a truncated body as complete.
		body.pipe(res, { end: false });
		body.once("end", () => (cutOff() ? closeDroppedStream() : res.end()));
		body.once("close", () => {
			if (!res.writableEnded) closeDroppedStream();
		});
	};

	const forwardOverHttp1 = (req: ProxyRequest, res: ProxyResponse, path: string, kind?: PreviewTarget["kind"]): void => {
		const proxied = upstreamRequest(
			{
				host: hostname,
				port: upstreamPort,
				method: req.method,
				path,
				headers: forwardHeaders(req.headers, kind),
			},
			(upstreamRes) => relayResponse(res, upstreamRes.statusCode ?? 502, upstreamRes.headers, upstreamRes, req, path, kind),
		);
		proxied.setTimeout(0);
		proxied.on("error", (error: Error) => answerUpstreamFailure(res, error, req.method, path, kind));
		// Closing an EventSource or tab must also close its upstream stream.
		// Otherwise the remote daemon keeps the SSE request alive after the
		// renderer is gone, and proxy shutdown can leave orphaned connections.
		// writableEnded, not writableFinished: an HTTP/2 response reports
		// finished once its stream closes, a browser's reset included.
		res.once("close", () => {
			if (!res.writableEnded) proxied.destroy();
		});
		req.pipe(proxied);
	};

	// Node's HTTP/2 client ends a GET, HEAD or DELETE with its headers unless
	// told otherwise, which would drop the body a DELETE can carry.
	const hasBody = (req: ProxyRequest): boolean =>
		Number(req.headers["content-length"] ?? 0) > 0 ||
		req.headers["transfer-encoding"] !== undefined ||
		(req as Partial<Http2ServerRequest>).stream?.endAfterHeaders === false;

	// The caller holds a slot for the request (acquireStream); it is freed once
	// the response headers arrive or the stream closes without them.
	const forwardOverSession = (session: ClientHttp2Session, req: ProxyRequest, res: ProxyResponse, path: string, kind: PreviewTarget["kind"] | undefined, retry?: () => void): void => {
		// Closing an EventSource or tab must also close its upstream stream.
		let stream: ReturnType<ClientHttp2Session["request"]> | undefined;
		let clientGone = false;
		res.once("close", () => {
			clientGone = !res.writableEnded;
			if (clientGone) stream?.close(http2Constants.NGHTTP2_CANCEL);
		});
		let pending = true;
		const settle = () => {
			if (!pending) return;
			pending = false;
			releaseStream();
		};
		const headers = forwardHeaders(req.headers, kind);
		delete headers.host; // HTTP/2 names the host in :authority
		const method = req.method ?? "GET";
		try {
			stream = session.request(
				{ ...headers, ":method": method, ":path": sessionPath(session, path), ":authority": upstream.host },
				hasBody(req) ? { endStream: false } : undefined,
			);
		} catch (error) {
			settle();
			answerUpstreamFailure(res, error as Error, req.method, path, kind);
			return;
		}
		const upstreamStream = stream;
		// The host never acted on a stream it refused (RFC 9113 §8.7), and a GET
		// or HEAD is safe to send again when its session was lost (a reset
		// tunnel) before it was answered: the request goes again, if the caller
		// allows, instead of answering 502.
		const safe = method === "GET" || method === "HEAD";
		const retriable = () => retry !== undefined &&
			(upstreamStream.rstCode === http2Constants.NGHTTP2_REFUSED_STREAM || (safe && session.destroyed));
		let responded = false;
		let failure: Error | undefined;
		upstreamStream.once("close", () => {
			settle();
			// Closed before its response: the host restarted, the tunnel closed or
			// the stream was reset. Node reports a cancelled stream without "error".
			if (responded || clientGone || res.writableEnded) return;
			const reason = failure?.message ?? `stream closed with code ${upstreamStream.rstCode}`;
			if (!retriable()) return void answerUpstreamFailure(res, new Error(reason), req.method, path, kind);
			// The first try's failure, which would otherwise leave no trace.
			warn(`upstream ${upstream.host} failed on ${method} ${safeLogPath(path, kind)} (${reason}); sending it again`);
			retry?.();
		});
		upstreamStream.once("response", (responseHeaders) => {
			responded = true;
			settle();
			// A cut stream ends with its session destroyed, often with code 0.
			// The stream's own destroyed flag can't tell: when a small answer's
			// close lands in the same read as its headers (as through the
			// tunnel), Node destroys the finished stream before "end".
			relayResponse(res, Number(responseHeaders[":status"]), responseHeaders as IncomingHttpHeaders, upstreamStream, req, path, kind,
				() => session.destroyed || upstreamStream.rstCode !== http2Constants.NGHTTP2_NO_ERROR);
		});
		upstreamStream.on("error", (error: Error) => {
			failure = error;
			if (!retriable()) answerUpstreamFailure(res, error, req.method, path, kind);
		});
		req.pipe(upstreamStream);
	};

	const handleRequest = async (req: ProxyRequest, res: ProxyResponse): Promise<void> => {
		// HTTP/2 carries the host in :authority rather than a Host header.
		const host = req.headers.host ?? (req as Http2ServerRequest).authority;
		const preview = previewPath(host, req.url, req.method);
		const renderOrigin = host && previewHosts.get(host.toLowerCase().replace(/:\d+$/, ""))?.kind === "render";
		const path = renderOrigin ? preview?.path ?? null : preview?.path ?? stripToken(req.url);
		if (path === null) {
			res.writeHead(404, {
				"content-type": "application/json",
				...corsHeaders,
			});
			res.end('{"error":"unknown path"}');
			return;
		}
		if ((!preview && !validControlOrigin(req))) {
			res.writeHead(403, { "content-type": "application/json" });
			res.end('{"error":"preview origin mismatch"}');
			return;
		}
		if (req.method === "OPTIONS") {
			res.writeHead(204, {
				...corsHeaders,
				"access-control-allow-headers": String(req.headers["access-control-request-headers"] ?? "content-type"),
				...(req.headers["access-control-request-private-network"] === "true"
					? { "access-control-allow-private-network": "true" }
					: {}),
				"access-control-max-age": "600",
			});
			res.end();
			return;
		}
		// The browser may leave while the slot, session or identity check is
		// pending; an HTTP/2 response has no "destroyed" to say so afterwards.
		let left = false;
		res.once("close", () => { left = true; });
		const forward = async (mayRetry: boolean): Promise<void> => {
			// The slot before the session: one taken before a long wait for a slot
			// may have closed (a GOAWAY) by the time it ends.
			if (!(await acquireStream(preview !== null, res))) return;
			let session: ClientHttp2Session | null = null;
			try {
				session = await sessionForRequest(mayRetry);
				if (!session) await verifyUpstream();
			} catch (error) {
				if (closing || unreachable(error)) answerUpstreamFailure(res, error as Error, req.method, path, preview?.kind);
				else answerIdentityFailure(res, error, req.method, path, preview?.kind);
			}
			// Only a request sent over the session keeps its slot.
			if (!session || left || res.writableEnded) releaseStream();
			if (left || res.writableEnded) return;
			if (session) forwardOverSession(session, req, res, path, preview?.kind, mayRetry && !hasBody(req) ? () => void forward(false) : undefined);
			else forwardOverHttp1(req, res, path, preview?.kind);
		};
		await forward(true);
	};

	const handleUpgrade = (req: IncomingMessage, socket: Socket, head: Buffer): void => {
		const preview = previewPath(req.headers.host, req.url, req.method);
		if (req.headers.host && previewHosts.get(req.headers.host.toLowerCase().replace(/:\d+$/, ""))?.kind === "render") { socket.destroy(); return; }
		// Static preview hosts never tunnel sockets. In particular a path
		// containing the control token must not fall back to the daemon mux.
		if (preview) {
			socket.destroy();
			return;
		}
		const path = stripToken(req.url);
		if (path === null) {
			socket.destroy();
			return;
		}
		if ((!preview && !validControlOrigin(req))) {
			socket.destroy();
			return;
		}
		const stopPending = () => {
			tunnels.delete(stopPending);
			socket.destroy();
		};
		tunnels.add(stopPending);
		socket.once("close", stopPending);
		void verifyUpstream().then(() => {
			tunnels.delete(stopPending);
			socket.off("close", stopPending);
			if (socket.destroyed) return;
			const upstreamSocket = dialUpstream(() => {
				const headers = forwardHeaders(req.headers, undefined);
				if (!preview) {
					delete headers["sec-fetch-site"];
					delete headers["sec-fetch-mode"];
					delete headers["sec-fetch-dest"];
				}
				const lines = [`${req.method} ${path} HTTP/1.1`];
				// The WebSocket-specific headers were stripped as hop-by-hop; restore
				// the two the handshake requires, with the credential injected above.
				headers.connection = "Upgrade";
				headers.upgrade = String(req.headers.upgrade ?? "websocket");
				for (const [name, value] of Object.entries(headers)) {
					for (const v of Array.isArray(value) ? value : [value]) lines.push(`${name}: ${v}`);
				}
				upstreamSocket.write(lines.join("\r\n") + "\r\n\r\n");
				if (head.length > 0) upstreamSocket.write(head);
				socket.pipe(upstreamSocket);
				upstreamSocket.pipe(socket);
			});
			upstreamSocket.on("error", (error: Error) => {
				warn(`upstream ${upstream.host} tunnel failed on ${safeLogPath(path, undefined)} (${error.message})`);
			});
			const drop = () => {
				tunnels.delete(drop);
				socket.destroy();
				upstreamSocket.destroy();
			};
			tunnels.add(drop);
			// http.Server keeps upgraded sockets half-open (allowHalfOpen), so a peer
			// that only sends FIN never triggers "close" — tear the pair down on
			// "end" too or every closed terminal leaks a socket to the remote host.
			for (const event of ["error", "end", "close"] as const) {
				upstreamSocket.on(event, drop);
				socket.on(event, drop);
			}
		}).catch((error: Error) => {
			warn(`upstream ${upstream.host} ${unreachable(error) ? "unreachable" : "identity check failed"} on ${safeLogPath(path, undefined)} (${failureText(error)})`);
			stopPending();
		});
	};

	server.on("request", (req, res) => void handleRequest(req, res));
	server.on("upgrade", (req, socket: Socket, head: Buffer) => handleUpgrade(req, socket, head));

	// Previews are served over HTTPS too, so the browser panel speaks HTTP/2 to
	// them (see preview-certificate.ts). HTTP/1.1 stays on for WebSockets.
	const { cert, key } = previewCertificate();
	const secureServer = createSecureServer({ cert, key, allowHTTP1: true });
	const secureSockets = new Set<TLSSocket>();
	secureServer.on("secureConnection", (socket: TLSSocket) => {
		secureSockets.add(socket);
		socket.once("close", () => secureSockets.delete(socket));
	});
	secureServer.on("request", (req, res) => void handleRequest(req, res));
	secureServer.on("upgrade", (req: IncomingMessage, socket: Socket, head: Buffer) => handleUpgrade(req, socket, head));
	const securePort = await listenOnStablePort(secureServer, originMac("port"));

	await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
	const { address: listeningAddress, port } = server.address() as AddressInfo;
	log(`started on 127.0.0.1:${port} (previews on ${securePort}) for ${upstream.host}`);
	return {
		base: `http://127.0.0.1:${port}/${token}`,
		renderUrl: (sessionId, resource) => {
			const entry = remoteRenderPath(sessionId, resource);
			const entityTag = "artifactPath" in resource
				? resource.savedFingerprint ? `"${resource.savedFingerprint}"` : resource.entityTag
				: undefined;
			const key = JSON.stringify([entry, entityTag]);
			let host = renderHosts.get(key);
			if (!host) {
				host = `ao-render-${randomBytes(16).toString("hex")}.localhost`;
				renderHosts.set(key, host);
				previewHosts.set(host, { sessionId, kind: "render", entry, entityTag });
			}
			return `http://${host}:${port}/`;
		},
		isRenderUrl: (raw) => {
			try {
				const url = new URL(raw);
				return url.protocol === "http:" && !url.username && !url.password && url.port === String(port) && url.pathname === "/" && !url.search && previewHosts.get(url.hostname)?.kind === "render";
			} catch { return false; }
		},
		listeningAddress,
		previewUrl: (sessionId, sourceUrl) => {
			if (!sessionId || sessionId.length > 256) throw new Error("invalid preview session");
			const raw = sourceUrl.trim();
			if (!raw) {
				const previous = previewSessions.get(sessionId);
				if (previous) { previewHosts.delete(previous.host); previewSessions.delete(sessionId); }
				return "";
			}
			const parsed = new URL(/^(?:localhost|127\.\d+\.\d+\.\d+|0\.0\.0\.0|\[::1\])(?::\d+)?(?:[/?#]|$)/i.test(raw) ? `http://${raw}` : raw);
			if (parsed.protocol !== "http:" && parsed.protocol !== "https:") throw new Error("unsupported preview URL");
			if (parsed.hostname === previewHostForSession(sessionId, "ao-preview-artifact")) {
				// Keep an independent read-only origin per session for artifact assets.
				let artifact = artifactHosts.get(sessionId);
				if (!artifact) {
					const host = `ao-preview-${randomBytes(16).toString("hex")}.localhost`;
					artifact = { host: `${host}:${port}`, sourceHref: parsed.href };
					artifactHosts.set(sessionId, artifact);
					previewHosts.set(host, { sessionId, kind: "artifact", entry: "" });
				}
				return `http://${artifact.host}${parsed.pathname}${parsed.search}${parsed.hash}`;
			}
			const previous = previewSessions.get(sessionId);
			if (previous?.sourceUrl === sourceUrl) return previous.url;
			if (previous) {
				previewHosts.delete(previous.host);
				previewSessions.delete(sessionId);
			}
			let kind: PreviewTarget["kind"];
			const previewHost = parsed.hostname.replace(/^\[|\]$/g, "").replace(/\.+$/, "");
			const loopback = previewHost === "localhost" || previewHost === "0.0.0.0" || previewHost === "::1" ||
				(isIP(previewHost) === 4 && previewHost.startsWith("127.")) ||
				(isIP(previewHost) === 6 && /^::ffff:7f[0-9a-f]{2}:/i.test(previewHost));
			if (previewHost === previewHostForSession(sessionId)) kind = "static";
			else if (loopback) throw new Error("local application previews are not supported");
			else if (previewHost.endsWith(".localhost")) throw new Error("preview does not belong to this session");
			else return sourceUrl;
			// Per kind too: a static preview (HTML an agent wrote) must not share the app's storage.
			const host = `ao-preview-${originMac(`${kind}\n${sessionId}`).toString("hex", 0, 16)}.localhost`;
			previewHosts.set(host, { sessionId, kind, entry: parsed.pathname });
			const url = `https://${host}:${securePort}${parsed.pathname}${parsed.search}${parsed.hash}`;
			previewSessions.set(sessionId, { host, sourceUrl, sourceHref: parsed.href, url });
			return url;
		},
		externalUrl: (url) => {
			let parsed: URL;
			try { parsed = new URL(url); } catch { return url; }
			const target = previewHosts.get(parsed.hostname);
			if (!target) return url;
			// The plain server: the system browser does not trust the preview certificate.
			parsed.protocol = "http:";
			parsed.port = String(port);
			return parsed.href;
		},
		close: () =>
			new Promise((resolve) => {
				// close() alone waits on keep-alive and tunnelled sockets forever;
				// a deactivated proxy must actually stop serving.
				closing = true;
				for (const drop of tunnels) drop();
				server.closeAllConnections();
				for (const socket of secureSockets) socket.destroy();
				void upstreamSession?.then((session) => session.destroy(), () => undefined);
				let open = 2;
				const closed = () => {
					if (--open > 0) return;
					log(`stopped on 127.0.0.1:${port} for ${upstream.host}`);
					resolve();
				};
				server.close(closed);
				secureServer.close(closed);
			}),
	};
}
