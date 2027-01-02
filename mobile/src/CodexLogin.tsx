import { CircleCheck, KeyRound } from "lucide-react";
import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import type { components } from "../../frontend/src/api/schema";
import { ChevronIcon } from "../../packages/product-ui/src/icons";
import { BusyIcon } from "./BusyIcon";
import { HostError, type PairedClient, type WriteGuard } from "./client";
import { Sheet } from "./Surface";

type Login = components["schemas"]["AgentLoginSnapshot"];
type Check = "checking" | "confirmed" | "unconfirmed";

const POLL_MS = 2_000;
const CHECK_ATTEMPTS = 4;
const agent = "codex";

const Entry = createContext<{ open: (opener: HTMLElement) => void; state: string } | undefined>(undefined);

const wait = (ms: number) => new Promise(resolve => setTimeout(resolve, ms));
const gone = (error: unknown) => error instanceof HostError && error.body?.code === "AGENT_AUTH_OPERATION_NOT_FOUND";

function explain(error: unknown) {
	if (!(error instanceof HostError)) return "Connection interrupted. Try again once the host reconnects.";
	if (error.unsupported) return "This daemon doesn’t support sign-in from a phone. Update it, then try again.";
	switch (error.body?.code) {
		case "AGENT_AUTH_UNAVAILABLE": return "Codex isn’t available on the host. Check its installation on Desktop.";
		case "AGENT_AUTH_IN_PROGRESS": return "Another Codex sign-in is starting or stopping on the host. Try again shortly.";
		case "UPDATE_IN_PROGRESS": return "The daemon is updating. Try again when it finishes.";
		default: return "Couldn’t reach Codex sign-in on the host. Try again.";
	}
}

/**
 * Signs the host's own Codex login in with a device code. State sits above the
 * workspace so it survives the reconnect after a trip to the browser. If Android
 * ends the app meanwhile, starting again recovers the login the host still holds.
 */
export function CodexLoginProvider({ host, client, children }: { host: string; client?: PairedClient; children: ReactNode }) {
	const [opener, open] = useState<HTMLElement>();
	const [login, setLogin] = useState<Login>();
	const [check, setCheck] = useState<Check>();
	const [busy, setBusy] = useState(false);
	const [problem, setProblem] = useState("");
	const id = login?.id;
	const running = login?.status === "running";

	useEffect(() => {
		if (!client || !id || !running) return;
		const stop = new AbortController();
		let timer: ReturnType<typeof setTimeout>;
		async function poll() {
			try {
				const { body } = await client!.read("getAgentUILogin", { agent, operationId: id! }, stop.signal);
				if (stop.signal.aborted) return;
				setLogin(body);
				setProblem("");
			} catch (error) {
				if (stop.signal.aborted || client!.signal.aborted) return;
				// A daemon restart drops the login, so its code no longer works.
				if (gone(error)) return setLogin(previous => previous && { ...previous, status: "timed_out" });
				setProblem(explain(error));
			}
			timer = setTimeout(poll, POLL_MS);
		}
		void poll();
		return () => { stop.abort(); clearTimeout(timer); };
	}, [client, id, running]);

	// The login command exiting is not proof. Ask the host to use the credential.
	useEffect(() => {
		if (!client || login?.status !== "succeeded" || check !== "checking") return;
		const stop = new AbortController();
		async function confirm() {
			for (let attempt = 0; attempt < CHECK_ATTEMPTS; attempt++) {
				if (attempt) await wait(POLL_MS);
				if (stop.signal.aborted) return;
				try {
					const { body } = await client!.read("probeAgent", { agent }, stop.signal);
					if (body.agent.authStatus !== "authorized") continue;
					// Task forms read the account list, which still holds the old login.
					await client!.read("listAgentAccounts", { refresh: true }, stop.signal).catch(() => undefined);
					if (!stop.signal.aborted) setCheck("confirmed");
					return;
				} catch {
					// A replacement connection starts this check again.
					if (stop.signal.aborted || client!.signal.aborted) return;
				}
			}
			if (!stop.signal.aborted) setCheck("unconfirmed");
		}
		void confirm();
		return () => stop.abort();
	}, [client, login?.status, check]);

	async function act(action: (client: PairedClient, guard: WriteGuard) => Promise<void>) {
		if (busy || !client?.writable) return;
		setBusy(true);
		setProblem("");
		try {
			// Project events must not invalidate a decision about the host.
			await action(client, { signal: client.signal, continuity: client.continuity, current: () => client.writable, dispose() {} });
		} catch (error) {
			setProblem(explain(error));
		} finally {
			setBusy(false);
		}
	}
	const start = () => act(async (api, guard) => {
		setLogin(undefined);
		setCheck("checking");
		try {
			setLogin((await api.write("startAgentUILogin", { agent, method: "device_code" }, guard)).body);
		} catch (error) {
			const held = error instanceof HostError && error.body?.code === "AGENT_AUTH_IN_PROGRESS" && error.body.details?.operationId;
			if (typeof held !== "string") throw error;
			setLogin((await api.read("getAgentUILogin", { agent, operationId: held })).body);
		}
	});
	const cancel = () => act(async (api, guard) => {
		await api.write("cancelAgentUILogin", { agent, operationId: id! }, guard).catch(error => { if (!gone(error)) throw error; });
		setLogin(undefined);
	});
	async function visit(code: string) {
		setProblem("");
		await client?.openCodexDevicePage(code).catch(() =>
			setProblem("Couldn’t open a browser. Go to auth.openai.com/codex/device and enter the code."));
	}

	const foreign = running && login.method !== "device_code";
	const code = running && !foreign ? login.deviceCode : undefined;
	const confirmed = login?.status === "succeeded" && check === "confirmed";
	const unconfirmed = login?.status === "succeeded" && check === "unconfirmed";
	const offline = !client?.writable;
	const state = running ? "Waiting for approval" : confirmed ? "Signed in" : "Use a device code";
	const close = () => open(undefined);

	function body() {
		if (foreign) return <p>Another Codex sign-in is already open on {host}. Stop it to sign in from this phone.</p>;
		if (code) return <>
			<p>Enter this code at <bdi>auth.openai.com/codex/device</bdi>, then come back here.</p>
			<div className="device-code" aria-label="Device code">{code}</div>
			<p className="login-state" role="status"><BusyIcon />Waiting for approval · Expires {
				new Date(login!.expiresAt).toLocaleTimeString([], { hour: "numeric", minute: "2-digit" })}</p>
		</>;
		if (running || busy && !login) return <p className="login-state" role="status"><BusyIcon />Getting a code…</p>;
		if (confirmed) return <p className="login-state ok" role="status"><CircleCheck />Codex is signed in on {host}.</p>;
		if (unconfirmed) return <p role="alert">Sign-in finished, but {host} couldn’t confirm it. Check again or get a new code.</p>;
		if (login?.status === "succeeded") return <p className="login-state" role="status"><BusyIcon />Confirming sign-in…</p>;
		return <>
			{login?.status === "timed_out" && <p role="alert">That code expired. Get a new one.</p>}
			{login?.status === "failed" && <p role="alert">Sign-in didn’t finish. Check that device code login is allowed, then get a new code.</p>}
			<p>Sign in with ChatGPT in this phone’s browser. This replaces the default Codex login on {host}.</p>
			<small>Device code login must be on in ChatGPT’s security settings. In a workspace, an admin may need to allow it.</small>
		</>;
	}
	function actions() {
		if (foreign) return <button className="secondary" disabled={busy || offline} onClick={cancel}>Stop the other sign-in</button>;
		if (running) return <>
			<button className="ghost" disabled={busy || offline} onClick={cancel}>Cancel sign-in</button>
			{code && <button disabled={busy || offline} onClick={() => void visit(code)}>Copy and open</button>}
		</>;
		if (confirmed) return <button className="secondary" onClick={close}>Done</button>;
		if (login?.status === "succeeded" && !unconfirmed) return undefined;
		return <>
			{unconfirmed && <button className="ghost" disabled={offline} onClick={() => setCheck("checking")}>Check again</button>}
			<button disabled={busy || offline} onClick={start}>{login ? "Get a new code" : "Get a code"}</button>
		</>;
	}

	return <Entry.Provider value={{ state, open: element => {
		if (confirmed) setLogin(undefined);
		setProblem("");
		open(element);
	} }}>
		{children}
		{opener && <Sheet small title="Codex sign-in" returnFocus={opener} close={close} actions={actions()}>
			<div className="codex-login">
				{body()}
				{offline ? <p role="status">Waiting for {host} to reconnect…</p> : problem && <p role="alert">{problem}</p>}
			</div>
		</Sheet>}
	</Entry.Provider>;
}

export function CodexLoginEntry() {
	const entry = useContext(Entry);
	return entry && <button className="task-row" onClick={event => entry.open(event.currentTarget)}>
		<KeyRound /><span><strong>Codex sign-in</strong><small>{entry.state}</small></span><ChevronIcon direction="right" />
	</button>;
}
