import { Pull } from "./Pull";
import { useContext, useLayoutEffect, useRef, useState } from "react";
import { getAgentIdentity } from "../../packages/product-ui/src/agents";
import { composerView, dispose, FileComposer } from "./Attachments";
import { HostError, type PairedClient, type Session, type StandaloneScope } from "./client";
import { taskRoute, useLive, useWriteState } from "./discovery";
import { local, validateSelection, type FileEntry } from "./files";
import { Connection, connectionProgress, ScreenHeader } from "./Header";
import type { Host } from "./hosts";
import { LaunchApproval } from "./LaunchApproval";
import { launchPolicy, readLaunchModes, useLaunchModes } from "./launchPolicy";
import { MemorySwitch } from "./LaunchMemories";
import type { Navigation } from "./Shell";
import { chatAgents, chatOptions, chatSelection, checkReadiness, checkStandalone, openingBody,
	standaloneReceipt, type ChatSettings, type Opening } from "./standalone";
import { Confirmation, Sheet } from "./Surface";
import { needsReceipt, problem } from "./taskLaunch";
import { Choice, ProviderFields } from "./WorkFields";
import { useDraft, useSaveDrafts, useView } from "./Workspace";
import { known } from "./workSettings";
import { WorkspaceIcon } from "./WorkspaceIcon";

interface Props { host: Host; client?: PairedClient; nav: Navigation }
const initial: ChatSettings = { worker: "", account: "", model: "", effort: "" };
const scopeFor = (instance: string): StandaloneScope =>
	({ project: "", owner: "standalone", kind: "standalone", draft: "first", version: "1", instance });
const label = (id: string) => id ? getAgentIdentity(id).label : "Choose agent";

function explain(error: unknown, policy?: string) {
	if (error instanceof HostError) {
		if (error.unsupported || error.status === 404 && error.operation === "getStandaloneLaunch")
			return "Update AO on the host to start a new chat. Existing chats are still available.";
		if (error.operation === "getStandaloneReceipt" && error.status === 409)
			return error.body?.code === "CLIENT_REQUEST_INCOMPLETE" ? "The host hasn’t finished starting this chat." :
				"Couldn’t verify this chat and its recipient. Check General Chat on the host.";
		if (/ACCOUNT|AUTH/.test(error.body?.code ?? "")) return "Check the account and sign-in on the host.";
	}
	return problem(error, policy);
}

export function NewChat(props: Props) {
	// The index and all draft fields are committed together by the paired draft store.
	const [id, select] = useView<string | undefined>({ project: "", form: "standalone" }, "new", undefined);
	useLayoutEffect(() => { if (!id) select(crypto.randomUUID()); }, [id]);
	return id && <FirstMessage key={id} {...props} id={id} select={select} />;
}

function FirstMessage({ host, client, nav, id, select }: Props & { id: string; select: (id?: string) => void }) {
	const scope = scopeFor(id);
	const view = composerView(scope);
	const address = { handle: host.handle, scope };
	const [draft, setDraft, currentDraft] = useDraft(view);
	const [files, setFiles] = useView<FileEntry[]>(view, "files", []);
	const [settings, change] = useView<ChatSettings>(view, "settings", initial);
	const [attempt, remember, currentAttempt] = useView<Opening | undefined>(view, "form", undefined);
	const durable = useSaveDrafts();
	const [next] = useState(() => crypto.randomUUID());
	const [, copy] = useDraft(composerView(scopeFor(next)));
	const [editing, edit] = useState(false);
	const [separating, separate] = useState(false);
	const [occupied, markOccupied] = useState(false);
	const [error, report] = useState("");
	const [sending, lock] = useState(false);
	const active = useRef<AbortController | null>(null);
	const editor = useRef<HTMLTextAreaElement>(null);
	useLayoutEffect(() => { editor.current?.focus({ preventScroll: true }); }, []);
	useLayoutEffect(() => () => active.current?.abort(), [client]);
	const { phase } = useContext(Connection);
	const state = useWriteState(client);
	const catalogue = useLive(client, "", "chat-agents", chatAgents, { watch: false });
	const agents = catalogue.value ?? [];
	const { worker } = settings;
	const installed = catalogue.verified && agents.some(a => a.id === worker);
	const config = useLive(installed ? client : undefined, "", worker,
		(api, signal) => chatOptions(api, worker, signal), { watch: false });
	const options = installed && config.verified ? config.value : undefined;
	const selection = options && chatSelection(settings, options);
	const modes = useLaunchModes(options ? client : undefined, "", worker, settings.account || selection?.login?.id,
		settings.model || selection?.selected?.id);
	const policy = launchPolicy(worker, settings.approval, modes.offer);
	useLayoutEffect(() => {
		if (attempt || sending) return;
		if (!worker && agents.length) {
			const agent = agents.find(a => a.effectiveReadiness === "ready") ?? agents[0];
			if (known(agent.id)) change({ ...settings, worker: agent.id });
		} else if (settings.useMemories === undefined && (options || !client || config.error || catalogue.error))
			change({ ...settings, useMemories: !!options?.memory.key });
	}, [worker, options, catalogue.value, catalogue.error, config.error, client, attempt, sending]);
	function refresh() {
		report("");
		catalogue.refresh();
		config.refresh();
		modes.refresh();
	}
	function finish(row?: Session) {
		const latest = currentDraft();
		const keep = !row || latest.text !== currentAttempt()?.body.prompt;
		if (keep) copy(latest);
		setDraft(undefined);
		change(undefined);
		setFiles(undefined);
		remember(undefined);
		select(keep ? next : undefined);
		dispose(address, files);
		if (row) {
			client?.invalidate();
			nav.replace(taskRoute(row));
		}
	}
	// A restored editor or a new connection can only look up the exact receipt.
	// Native file access is unnecessary for a committed launch.
	const lookup = useLive(attempt && !sending ? client : undefined, "", JSON.stringify([id, sending, attempt?.acknowledged, attempt?.conflict]),
		(api, signal) => standaloneReceipt(api, id, attempt!, signal), { watch: false });
	const verified = lookup.verified && !lookup.loading;
	useLayoutEffect(() => {
		if (verified && lookup.value && attempt && !sending && !active.current && attempt === currentAttempt()) finish(lookup.value);
	}, [lookup.value, verified, attempt, sending]);
	const missing = verified && lookup.value === null;
	// Loading the catalogue, settings and policy is one wait. Only a settled
	// problem belongs in the draft with a recovery action.
	const choosing = !worker && agents.length > 0 && !attempt && !sending;
	const issue = catalogue.error ? explain(catalogue.error) : !catalogue.verified || catalogue.loading || choosing ? "" :
		!installed ? "Choose an installed Chat agent in Settings or configure one on the host." :
		config.error ? explain(config.error) : !options || config.loading ? "" : selection?.issue || policy.issue;
	const preparing = !issue && (catalogue.loading || config.loading || !options || policy.checking);
	const changed = attempt && (draft.text !== attempt.body.prompt || JSON.stringify(files.filter(local).map(f => f.id)) !== JSON.stringify(attempt.ids));
	const blocked = preparing || !!issue || !policy.effective || !!attempt && (!missing || !!changed) || typeof settings.useMemories !== "boolean";
	async function send() {
		if (!client || !options || blocked || active.current || client.scope.handle !== host.handle || !files.every(local)) return;
		const control = new AbortController();
		active.current = control;
		const { signal } = control;
		const guard = client.guard("", []);
		const prompt = draft.text;
		const stale = () => signal.aborted || client.signal.aborted || currentDraft().text !== prompt;
		report("");
		markOccupied(false);
		lock(true);
		let submitted = false;
		try {
			// Check both the host capability and whether a pending upload committed since our last read.
			const recorded = await standaloneReceipt(client, id, attempt, signal);
			if (recorded) {
				if (!signal.aborted && !client.signal.aborted) finish(recorded);
				return;
			}
			await validateSelection(address, files);
			const body = openingBody(id, prompt, settings, options, policy);
			const fresh = await chatOptions(client, worker, signal);
			if (!await checkReadiness(client, fresh, settings, signal)) {
				report("Check installation and sign-in for " + label(worker) + " on the host, or choose another agent.");
				return;
			}
			const checked = launchPolicy(worker, settings.approval, await readLaunchModes(client, worker, signal));
			if (!checked.effective || checked.issue || policy.identity !== checked.identity || attempt?.policy && attempt.policy !== checked.identity) {
				modes.refresh();
				report(checked.checking ? "Couldn’t confirm approval policy. Check Settings before sending." :
					checked.issue || "Approval policy changed. Check " + policy.summary + " in Settings before sending.");
				return;
			}
			const refreshed = openingBody(id, prompt, settings, fresh, checked);
			if (attempt && !attempt.policy) {
				delete body.expectedApprovalMode;
				delete refreshed.expectedApprovalMode;
			}
			const request = { body, ids: files.map(f => f.id), policy: attempt && !attempt.policy ? undefined : checked.identity };
			if (JSON.stringify(body) !== JSON.stringify(refreshed) ||
				attempt && JSON.stringify(request) !== JSON.stringify(attempt)) {
				config.refresh();
				report("Launch settings changed. Check Settings before sending.");
				return;
			}
			if (stale()) return;
			if (!attempt) remember(request);
			try { await durable(); }
			catch {
				if (!attempt) remember(undefined);
				report("Couldn’t save the first message on this phone. Nothing sent.");
				return;
			}
			if (stale()) {
				// An edit or Back while saving cancelled before the native write.
				if (!attempt && currentAttempt() === request) remember(undefined);
				return;
			}
			submitted = true;
			const response = await client.write("spawnStandalone", { scope, body, ids: request.ids, retained: [] }, guard, signal);
			if (signal.aborted || client.signal.aborted) return;
			try {
				remember({ ...request, acknowledged: checkStandalone(response.body.session, body) });
			} catch {
				remember({ ...request, conflict: true });
			}
		} catch (cause) {
			if (signal.aborted || client.signal.aborted) return;
			if (submitted && cause instanceof HostError && cause.body?.code === "CLIENT_REQUEST_CONFLICT") {
				const saved = currentAttempt();
				if (saved) remember({ ...saved, conflict: true });
			} else if (submitted && !attempt && !needsReceipt(cause)) {
				// Even a provider-specific rejection may leave a worker holding the ID.
				// Only an exact, empty receipt releases this draft for editing.
				const saved = currentAttempt();
				const unused = await standaloneReceipt(client, id, undefined, signal).then(row => row === null, () => false);
				if (signal.aborted || client.signal.aborted || saved !== currentAttempt()) return;
				if (unused) {
					remember(undefined);
					refresh();
				}
			} else if (!attempt && cause instanceof HostError && cause.operation === "getStandaloneReceipt" && cause.status === 409) {
				// An older draft can have an occupied ID without a saved request.
				markOccupied(true);
			}
			if (!submitted && cause instanceof HostError && cause.status === 409 && cause.operation === "getStandaloneLaunch")
				config.refresh();
			report(explain(cause, policy.summary));
		} finally {
			guard.dispose();
			active.current = null;
			lock(false);
		}
	}
	const checkingReceipt = !!attempt && !missing && !lookup.error;
	const progress = state === "offline" ? undefined : sending ? "Starting chat…" : checkingReceipt ? "Checking first message…" :
		!error && preparing ? "Loading settings…" : undefined;
	function message() {
		if (state === "offline") return phase ? error : "Offline. Reconnect to check this chat before sending.";
		if (sending || checkingReceipt) return;
		if (attempt && lookup.error) return explain(lookup.error);
		if (changed) return "Your draft changed. The first message is still unconfirmed.";
		return error || issue || (attempt && "No receipt yet. Retry the same first message.");
	}
	const status = message();
	const read = () => Promise.all([catalogue.refreshIfIdle(), config.refreshIfIdle(), modes.refreshIfIdle()]);
	return <div className="chat new-chat">
		<ScreenHeader title="New chat" compact state={label(worker) + " · " + host.label} progress={editing ? undefined : progress}
			action={{ label: "Chat settings", icon: <WorkspaceIcon name="settings" />, disabled: sending || !!attempt, run: () => edit(true) }} />
		<div className="chat-start">
			{!editing && <Pull name="settings" read={read} />}
			{!editing && status && <p role="status">{status}</p>}
			{!editing && client && !sending && !checkingReceipt && <>
				{attempt && <button className="secondary" disabled={lookup.loading} onClick={lookup.refresh}>Check original receipt</button>}
				{(occupied || attempt && (missing || lookup.error?.status === 409)) &&
					<button className="ghost" onClick={() => separate(true)}>Prepare separate draft</button>}
				{!attempt && !occupied && !preparing && (error || issue) &&
					<button className="secondary" onClick={refresh}>Retry settings</button>}
			</>}
		</div>
		<FileComposer client={client} handle={host.handle} scope={scope} disabled={blocked}
			opening={{ editor, send, sending, locked: !!attempt, retry: !!attempt && !sending, progress }} />
		{editing && <Sheet title="Chat settings" subtitle={host.label} close={() => edit(false)}
			progress={connectionProgress(phase, progress)}>
			<div className="work-grid">
				<Choice label="Agent" wide value={worker} rows={agents.map(a => [a.id, label(a.id)])}
					change={worker => { report(""); if (known(worker)) change({ ...initial, worker, approval: settings.approval, useMemories: false }); }} />
				<ProviderFields settings={settings} options={options} showAccount={worker === "codex" || worker === "claude-code"}
					model={selection?.selected} patch={patch => { report(""); change({ ...settings, ...patch }); }} />
				<LaunchApproval policy={policy} recipient="General Chat" refresh={refresh} available={!!client && (!!options || !issue)}
					change={approval => { report(""); change({ ...settings, approval }); }} />
				<MemorySwitch choice={options?.memory ?? { note: client && preparing ? "" : "Check host availability." }} enabled={settings.useMemories === true}
					change={useMemories => { report(""); change({ ...settings, useMemories }); }} />
			</div>
			{issue && issue !== policy.summary && <p role="status">{issue}</p>}
			<Pull name="settings" read={read} />
		</Sheet>}
		{separating && <Confirmation title="Prepare separate draft?" cancel={() => separate(false)} confirmLabel="Prepare draft" confirm={() => finish()}>
			The original chat may still start. This stops checking its receipt and keeps your text. Select files again for the new chat.
		</Confirmation>}
	</div>;
}
