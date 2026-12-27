import { ScreenHeader } from "./Header";
import { useEffect, useRef, useState } from "react";
import { AttachmentList, digest, dispose } from "./Attachments";
import { HostError, type PairedClient, type Session } from "./client";
import { taskRoute, types, useLive, useWriteState } from "./discovery";
import { useEvidence } from "./Evidence";
import { local, validateSelection, type Address, type FileEntry } from "./files";
import type { Host } from "./hosts";
import type { Navigation } from "./Shell";
import { Confirmation, Sheet } from "./Surface";
import { checkTask, launchBody, problem, receipt, reviewLaunch, reviewSettings } from "./taskLaunch";
import { WorkFields, WorkReadiness, WorkSummary, WorkflowInfo } from "./WorkFields";
import { catalogue, initialSettings, validateWork, workOptions, type WorkSettings } from "./workSettings";
import { ReadingPane, useCommitView, useDraft, useView } from "./Workspace";
import "./new-task.css";

interface Props { project: string; host: Host; client?: PairedClient; nav: Navigation }
export const launchEditor = (project: string, draft = "new") => ({ project, instance: project, agent: project, version: "1", form: "launch/" + draft });

function useSettings(project: string, draft?: string) {
	const scope = launchEditor(project, draft);
	const [previous] = useView(scope, "type", initialSettings.taskType);
	return useView<WorkSettings>(scope, "settings", { ...initialSettings, taskType: previous });
}

export function PublishedWorkflows({ project, client, nav, host }: Props) {
	const [settings, save] = useSettings(project);
	const query = useLive(client, project, "published", (api, signal) => catalogue(api, project, signal));
	return <ReadingPane scope={{ project, form: "published" }} label="Published workflows">
		<section>
			<ScreenHeader title="Published workflows" />
			<p>{host.label} · {project} · Select a version for New task. Edit definitions on Desktop.</p>
			{query.error && <p role="alert">{problem(query.error)}</p>}
			{query.loading && <p role="status">Checking published versions…</p>}
			{query.value && !query.value.workflows.length && <p>No published task entry points. Publish a compatible workflow on Desktop.</p>}
			{query.value?.types.map(type => {
				const entries = query.value!.workflows.filter(d => d.taskType === type);
				return entries.length > 0 && <section key={type}>
					<h2>{types[type]}</h2>
					{entries.map(d => <section key={d.ref} data-anchor={d.ref}>
						<WorkflowInfo definition={d} />
						<button className="secondary" disabled={!client || !!query.error || query.loading} onClick={() => {
							save({ ...settings, taskType: type, workflowRef: d.ref, output: type === "planning" ? settings.output : "" });
							nav.open({ kind: "brief" });
						}}>Use {d.ref}</button>
					</section>)}
				</section>;
			})}
			<button className="secondary" disabled={!client || query.loading} onClick={query.refresh}>Refresh workflows</button>
		</section>
	</ReadingPane>;
}

interface Attempt { id: string; hash: string; draft?: string }

function needsReceipt(cause: unknown) {
	// Native decoding can fail after the host committed a successful response.
	if (!(cause instanceof HostError) || cause.failure === "INCOMPATIBLE") return true;
	if (cause.unsupported || cause.failure === "STALE" || cause.failure === "CANCELLED") return false;
	return !cause.status || cause.status >= 500 || cause.status === 408 ||
		/CLIENT_REQUEST|SPAWN_TIMEOUT|SPAWN_CANCELLED/.test(cause.body?.code ?? "");
}

export function NewTask({ project, host, client, nav, origin }: Props & { origin?: string }) {
	const scope = launchEditor(project, origin);
	const address: Address = { handle: host.handle,
		scope: { project, owner: project, instance: project, draft: origin ?? "new", version: "1", kind: "launch" } };
	const [settings, change] = useSettings(project, origin);
	const [title, rename] = useView(scope, "title", "");
	const [draft, setDraft] = useDraft(scope);
	const [files, setFiles] = useView<FileEntry[]>(scope, "files", []);
	const [attempt, remember] = useView<Attempt | undefined>(scope, "intentId", undefined);
	const commitAttempt = useCommitView<Attempt | undefined>(scope, "intentId");
	const [settingAside, setAside] = useState(false);
	const [picking, pick] = useState(false);
	const [access, setAccess] = useState<"checking" | "expired" | "ready">("checking");
	const [error, report] = useState("");
	const [reviewing, review] = useState(false);
	const [consent, confirm] = useState("");
	const [sending, send] = useState(false);
	const active = useRef<AbortController | null>(null);
	const { open, viewer } = useEvidence(scope, client);
	const state = useWriteState(client);
	const writable = state === "ready";
	const brief = { settings, files, title, prompt: draft.text };
	const fileKey = JSON.stringify(files);
	const draftKey = JSON.stringify(brief);
	const latest = useRef(draftKey);
	latest.current = draftKey;
	const config = useLive(client, project, "settings/" + settings.worker,
		(api, signal) => workOptions(api, project, settings.worker, signal));
	const options = config.value;
	const invalid = options && validateWork(brief, options, "direct");
	const blocked = !writable || !options || !!invalid || config.loading || !!config.error || picking || access !== "ready";
	const previewKey = JSON.stringify([client?.scope, draftKey, options && reviewSettings(settings, options), reviewing]);
	const check = useLive(reviewing ? client : undefined, project, previewKey,
		(api, signal) => reviewLaunch(api, address, brief, signal));
	const result = check.value;
	const publisher = result?.preview?.panel?.active;
	const consentIdentity = reviewing && writable && !check.error ? result?.identity : undefined;
	const current = result && !!consentIdentity && !check.loading && !result.issues.length;
	const checked = !!current && consent === result.identity;
	const disabled = blocked || sending || !current || !!publisher && !checked;

	useEffect(() => {
		let live = true;
		setAccess("checking");
		void validateSelection(address, files).then(() => { if (live) setAccess("ready"); },
			() => { if (live) setAccess("expired"); });
		return () => { live = false; };
	}, [fileKey, client]);
	useEffect(() => () => active.current?.abort(), []);
	useEffect(() => {
		// A click can be queued after the preview renders but before this effect.
		// Compare the latest consent with the reviewed launch before clearing it.
		confirm(saved => saved === consentIdentity ? saved : "");
	}, [consentIdentity]);

	function complete(row: Session, clear: boolean) {
		if (clear && latest.current === draftKey) {
			dispose(address, files);
			setFiles(undefined);
			setDraft(undefined);
			rename(undefined);
			change(undefined);
		}
		remember(undefined);
		nav.replace(taskRoute(row, { tab: row.mode === "chat" ? "Chat" : "Summary" }));
		client?.invalidate();
	}

	// No confirmation survives navigation. Only read the receipt on reconnect,
	// including when local file descriptors were lost with the process.
	const lookup = useLive(attempt && !sending ? client : undefined, project,
		JSON.stringify([client?.scope, attempt?.id, sending]), async (api, signal) =>
			(await receipt(api, project, attempt!.id, signal)) ?? null);
	useEffect(() => {
		if (!attempt || !lookup.value || lookup.error || lookup.loading || !client || sending) return;
		let live = true;
		const found = lookup.value;
		void digest(draftKey).then(hash => {
			if (live && !client.signal.aborted) complete(found, hash === attempt.draft);
		});
		return () => { live = false; };
	}, [attempt, lookup.value, lookup.loading, lookup.error, client, sending, draftKey]);
	const missing = lookup.value === null && !lookup.error && !lookup.loading;
	const waiting = !!attempt && !missing;

	const incomplete = lookup.error?.body?.code === "CLIENT_REQUEST_INCOMPLETE";

	async function separate() {
		if (!incomplete || !attempt || active.current || !writable) return;
		const controller = new AbortController();
		active.current = controller;
		send(true);
		setAside(false);
		try {
			await commitAttempt(undefined, controller.signal);
			report("");
		} catch {
			report("Couldn’t set aside the launch. Check device storage and try again.");
		} finally {
			active.current = null;
			send(false);
		}
	}

	function close() {
		if (sending) return;
		active.current?.abort();
		review(false);
		confirm("");
	}

	async function start() {
		if (disabled || waiting || !client || !result || active.current) return;
		const controller = new AbortController();
		active.current = controller;
		const { signal } = controller;
		const version = client.version;
		send(true);
		report("");
		let submitted = false;
		try {
			if (attempt) {
				const found = await receipt(client, project, attempt.id, signal);
				if (found) {
					const same = await digest(draftKey) === attempt.draft;
					if (!signal.aborted && !client.signal.aborted) complete(found, same);
					return;
				}
			}
			const fresh = await reviewLaunch(client, address, brief, signal);
			if (fresh.identity !== result.identity || fresh.issues.length || !client.writable || client.version !== version ||
				latest.current !== draftKey) {
				confirm("");
				check.refresh();
				config.refresh();
				report("Launch details changed. Review the updated settings and publisher before starting.");
				return;
			}
			const body = launchBody(brief, fresh, consent);
			const upload = { scope: address.scope, ids: files.filter(local).map(f => f.id), retained: [] };
			const hash = await digest(JSON.stringify([upload, body]));
			const id = hash === attempt?.hash ? attempt.id : crypto.randomUUID();
			const original = await digest(draftKey);
			if (signal.aborted || client.signal.aborted) return;
			try {
				await commitAttempt({ id, hash, draft: original }, signal);
			} catch {
				confirm("");
				review(false);
				report("Couldn’t save the launch ID. Check device storage and review again.");
				return;
			}
			if (signal.aborted || client.signal.aborted || latest.current !== draftKey) return;
			submitted = true;
			const response = await client.write("spawnSession", { ...upload, body: { ...body, clientRequestId: id } }, version, signal);
			const row = checkTask(response.body.session, project);
			if (!signal.aborted && !client.signal.aborted) complete(row, true);
		} catch (cause) {
			if (signal.aborted) return;
			const uncertain = submitted && needsReceipt(cause);
			if (submitted && !uncertain) remember(undefined);
			confirm("");
			review(false);
			report(uncertain ? "Launch unconfirmed. Check the original receipt before retrying." : problem(cause));
		} finally {
			active.current = null;
			send(false);
		}
	}

	return <>
		<ReadingPane scope={scope} label="New task">
			<section className="new-task">
				<ScreenHeader title="New task" />
				{origin && <p>Unsent research draft. Select supporting files again before starting.</p>}
				<small>{host.label} · {project} · Chat</small>
				{attempt && <section className="workflow-info">
					<p role="status">{missing ? "No receipt yet. Review again to retry the same request. Changing it starts a separate task." :
						lookup.error ? problem(lookup.error) : "Checking the original launch…"}</p>
					<button className="secondary" disabled={!writable || lookup.loading} onClick={lookup.refresh}>Check original receipt</button>
					{incomplete && <button className="secondary" disabled={!writable || sending} onClick={() => setAside(true)}>
						Set aside launch
					</button>}
				</section>}
				<WorkFields mode="direct" scope={scope} settings={settings} title={title} rename={rename} options={options}
					change={next => { change(next); report(""); }}>
					<AttachmentList files={files} address={address} disabled={sending} checking={access === "checking"}
						expired={access === "expired"} preview={open} pending={picking} status={pick} change={setFiles} />
					{access === "expired" && <p role="alert">File access expired. Remove and reselect unavailable files.</p>}
				</WorkFields>
				{config.loading && <p role="status">Checking project settings…</p>}
				{config.error && <p role="alert">{problem(config.error)}</p>}
				{options && !options.agents.length && <p role="alert">No Chat agents available. Configure one on Desktop.</p>}
				<button className="secondary" disabled={!client || config.loading} onClick={config.refresh}>Refresh settings</button>
			</section>
		</ReadingPane>
		<div className="launch-actions">
			{error && !reviewing ? <p role="alert">{error}</p> : invalid && (draft.text.trim() || settings.workflowRef || settings.budget) ?
				<p role="status">{invalid}</p> : null}
			<button disabled={blocked || sending || waiting} onClick={() => { report(""); confirm(""); review(true); }}>
				{attempt ? "Review retry" : "Review & start"}
			</button>
		</div>
		{viewer}
		{settingAside && incomplete && <Confirmation title="Set aside this launch?" cancel={() => setAside(false)}
			confirmLabel="Set aside" disabled={!writable || sending} confirm={() => void separate()}>
			Inspect Tasks on the host first. The original task may still start. This stops checking its receipt and keeps your
			draft. Nothing is sent until you review and start a separate task.
		</Confirmation>}
		{reviewing && <Sheet title="Start this task?" close={close} actions={<>
			<button className="secondary" onClick={close} disabled={sending}>Edit</button>
			<button disabled={disabled || waiting} onClick={() => void start()}>{sending ? "Checking & starting…" : "Start task"}</button>
		</>}>
			{error && <p role="alert">{error}</p>}
			{!writable && <p role="status">Reconnect and review before starting.</p>}
			{check.loading && <p role="status">Checking agents, accounts and workflow…</p>}
			{check.error && <p role="alert">{problem(check.error)}</p>}
			{result && <div className="review-layout">
				<WorkSummary brief={brief} options={result.options} host={host.label} preview={result.preview} groupCost={result.groupCost}
					autoMerge={false} autoReview={result.options.defaults.autoReview} reviewers={result.options.defaults.reviewers} />
				<WorkReadiness issues={result.issues} preview={result.preview} checked={checked} disabled={sending || !current}
					consent={value => confirm(value && current ? result.identity : "")} />
			</div>}
			{(check.error || !!result?.issues.length) && <button className="secondary" disabled={!writable || sending}
				onClick={() => { confirm(""); check.refresh(); config.refresh(); }}>Retry preview</button>}
		</Sheet>}
	</>;
}
