import { ActionRow } from "./ActionRow";
import { ArrowRight, FilePenLine, Play, Trash2 } from "lucide-react";
import { effectiveWorkflow, implementationRef, workflowLabel } from "../../packages/product-ui/src/workflow-default";
import { useContext, useEffect, useLayoutEffect, useRef, useState } from "react";
import { ChevronIcon } from "../../packages/product-ui/src/icons";
import { BriefEditor } from "./BriefEditor";
import { AttachmentList, AttachmentRows, digest, dispose } from "./Attachments";
import { StaleWrite, type PairedClient, type Session } from "./client";
import { taskRoute, types, useLive, useWriteState } from "./discovery";
import { useEvidence } from "./Evidence";
import { local, validateSelection, type Address, type FileEntry } from "./files";
import { Connection, ScreenHeader, connection } from "./Header";
import type { Host } from "./hosts";
import type { Navigation } from "./Shell";
import { DelayedNotice, TaskWarning } from "./Status";
import { Confirmation, Sheet } from "./Surface";
import { launchPolicy, useLaunchModes } from "./launchPolicy";
import { useTaskReview } from "./taskReview";
import { rosterKey } from "./reviewerSettings";
import { checkTask, needsReceipt, launchBody, problem, receipt, reviewLaunch, reviewSettings } from "./taskLaunch";
import { useReviewOpening, WorkSummary } from "./WorkReview";
import { launchSections, WorkReadiness, WorkTitle } from "./WorkFields";
import { catalogue, initialSettings, taskMemories, selection, purpose, requirements, workflowName, workIssue, workOptions, type Definition, type WorkSettings } from "./workSettings";
import { DraftField, ReadingPane, useClearView, useCommitView, useDraft, useView } from "./Workspace";
import "./new-task.css";

interface Props { project: string; projectLabel?: string; host: Host; client?: PairedClient; nav: Navigation }
export const launchEditor = (project: string, draft = "new") => ({ project, instance: project, agent: project, version: "1", form: "launch/" + draft });

function useSettings(project: string, draft?: string) {
	const scope = launchEditor(project, draft);
	const [previous] = useView<WorkSettings["taskType"] | undefined>(scope, "type", undefined);
	const [saved, save] = useView<WorkSettings | undefined>(scope, "settings", undefined);
	const settings = saved ?? { ...initialSettings, taskType: previous ?? initialSettings.taskType };
	return [settings, save, !saved && !previous] as const;
}

// Keep version-specific drafts reachable even after a publication disappears.
function usePublishedDrafts(project: string) {
	return useView<string[]>({ project, form: "published" }, "edits", []);
}

function PublishedEntry({ project, nav, definition, disabled }: Pick<Props, "project" | "nav"> & {
	definition: Definition; disabled: boolean;
}) {
	const { ref, taskType } = definition;
	const origin = "published-" + ref;
	const [settings, save] = useSettings(project, origin);
	const [drafts, list] = usePublishedDrafts(project);
	const existing = drafts.includes(ref);
	const resume = existing && "Continue draft · " + workflowLabel(settings);
	const detail = [purpose(definition), requirements(definition), resume].filter(Boolean);
	return <button className="ghost published-entry" data-anchor={ref} aria-label={resume || "Use " + ref}
		aria-description={[workflowName(definition), types[taskType], ...detail].join(" · ")}
		disabled={disabled && !existing} onClick={event => {
			if (!existing) {
				save({ ...initialSettings, useMemories: "fresh", taskType, workflowRef: ref });
				list([...drafts, ref]);
			}
			nav.open({ kind: "brief", origin }, event.currentTarget);
		}}>
		<span><strong>{workflowName(definition)}</strong><bdi>{ref} · {types[taskType]}</bdi>
			{detail.map((line, i) => <small key={i}>{line}</small>)}</span>
		<ChevronIcon direction="right" />
	</button>;
}

export function PublishedWorkflows({ project, client, nav }: Props) {
	const [drafts] = usePublishedDrafts(project);
	const query = useLive(client, project, "published", (api, signal) => catalogue(api, project, signal));
	const workflows = query.value?.workflows;
	return <ReadingPane scope={{ project, form: "published" }} label="Published workflows" refresh={query.refreshIfIdle}>
		<section className="published-list">
			<ScreenHeader title="Published workflows" info="Select a version for New task. Edit definitions on Desktop."
				progress={query.loading && !query.verified ? "Loading workflows…" : undefined} />
			{query.error && <p role="alert">{problem(query.error)}</p>}
			{workflows && !workflows.length && <p>No published task entry points. Publish a compatible workflow on Desktop.</p>}
			{workflows?.map(d => <PublishedEntry key={d.ref} project={project} nav={nav} definition={d}
				disabled={!query.verified} />)}
			{drafts.filter(ref => !workflows?.some(d => d.ref === ref)).map(ref =>
				<ActionRow key={ref} data-anchor={ref} icon={<FilePenLine />} onClick={event =>
					nav.open({ kind: "brief", origin: "published-" + ref }, event.currentTarget)}>Continue phone draft · {ref}</ActionRow>)}
		</section>
	</ReadingPane>;
}

interface Automation { autoReview: boolean; autoMerge: boolean }
// Version 2 uploads always include useMemories. The native bridge cannot
// reproduce the omitted field of an unversioned request, even for Off.
interface Attempt {
	id: string; hash: string; draft?: string; version?: 2; automation?: Automation;
	approval?: WorkSettings["approval"]; policy?: string; reviewerKey?: string;
}

// A committed launch is final even when policy readback fails or another
// operator has since changed the task. Never treat that as a failed spawn.
async function confirmAutomation(api: PairedClient, row: Session, expected: Automation | undefined, signal: AbortSignal) {
	if (!expected) return true;
	try {
		const { body } = await api.read("getTaskAutoMerge", { sessionId: row.id }, signal);
		return row.autoReviewEnabled === expected.autoReview && body.taskId === row.id &&
			body.owner === "task" && body.enabled === expected.autoMerge;
	} catch {
		return false;
	}
}

export function NewTask({ project, host, client, nav, origin }: Props & { origin?: string }) {
	const scope = launchEditor(project, origin);
	const address: Address = { handle: host.handle,
		scope: { project, owner: project, instance: project, draft: origin ?? "new", version: "1", kind: "launch" } };
	const [settings, change, empty] = useSettings(project, origin);
	const clear = useClearView();
	const [, list, published] = usePublishedDrafts(project);
	const [discarding, discard] = useState(false);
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
	const [reviewNumber, nextReview] = useState(0);
	const [reviewed, pin] = useState("");
	const [opening, protect] = useReviewOpening();
	const [consent, confirm] = useState("");
	const [sending, send] = useState(false);
	const [unverified, warn] = useState<{ row: Session; matchedKey?: string }>();
	const active = useRef<AbortController | null>(null);
	const { open, viewer } = useEvidence(scope, client);
	// On recreation the editor must enter the top layer before its file preview.
	const [editorOpen, setEditorOpen] = useState(false);
	useLayoutEffect(() => setEditorOpen(true), []);
	const { phase, background } = useContext(Connection);
	const state = useWriteState(client);
	const writable = state === "ready";
	// JSON storage drops unset switches. Keep their order stable when restored
	// without changing the serialization of drafts predating both fields.
	const { autoReview, autoMerge, ...rest } = settings;
	const brief = { settings: { ...rest, autoReview, autoMerge }, files, title, prompt: draft.text };
	const fileKey = JSON.stringify(files);
	const draftKey = JSON.stringify(brief);
	const latest = useRef(draftKey);
	latest.current = draftKey;
	const config = useLive(client, project, "settings/" + settings.worker,
		(api, signal) => workOptions(api, project, settings.worker, signal));
	const options = config.value;
	const verified = writable && config.verified;
	const memory = verified && options ? taskMemories(options) :
		{ note: config.error ? "Can’t verify memories on this host." : !client ? "Reconnect to check memories." : "" };
	// Decide once, even if typing starts before the first response. An old
	// draft may contain only text, with no saved settings at all.
	const initialChoice = useRef<"default" | "off" | undefined>(!attempt && (settings.useMemories === "fresh" ||
		(empty && !draft.text && !title && !files.length && !origin)) ? "default" : "off");
	useLayoutEffect(() => {
		// Preserve pending draft hashes. Once editable for a new submission,
		// persist explicit Off on older drafts before computing the first hash.
		if (attempt || sending || !initialChoice.current) return;
		const fresh = initialChoice.current === "default";
		if (fresh && !verified && client && !config.error) return;
		const useMemories = fresh && !!memory.key;
		initialChoice.current = undefined;
		if (typeof settings.useMemories !== "boolean") change({ ...settings, useMemories });
	}, [attempt, sending, verified, client, config.error, settings, memory.key]);
	const selected = options && selection(settings, options);
	const worker = options?.defaults.worker ?? "";
	const modes = useLaunchModes(verified ? client : undefined, project, worker, settings.account || selected?.account?.id,
		selected?.modelId || selected?.model?.id);
	const policy = launchPolicy(worker, settings.approval, modes.offer, options?.defaults.config.permissions ?? "");
	const refresh = () => { config.refresh(); modes.refresh(); };
	const invalid = verified && options ? workIssue(brief, options, "direct") || (policy.issue ?
		{ section: "Agent" as const, field: "Approval policy", message: policy.issue } : undefined) : undefined;
	const blocked = !verified || !options || !policy.effective || !!invalid || picking || access !== "ready";
	const previewKey = JSON.stringify([client?.scope, draftKey, options && reviewSettings(settings, options), reviewNumber]);
	const check = useLive(reviewing ? client : undefined, project, previewKey, async (api, signal) => {
		const result = await reviewLaunch(api, address, brief, signal);
		if (result.policy) {
			const changed = result.policy.effective && policy.effective && result.policy.identity !== policy.identity;
			if (changed) result.issues.push("Approval policy changed. Choose Edit and check the new policy.");
			// Retry preview may have confirmed the editor's policy while this review was pending.
			if (!result.policy.effective || changed) modes.refresh();
		}
		if (attempt?.draft && await digest(draftKey) !== attempt.draft)
			result.issues.push("This request changed. Restore the original or prepare a separate draft.");
		return result;
	});
	const result = check.value;
	const publisher = result?.preview?.panel?.active;
	const problemField = result?.fieldIssue;
	const consentIdentity = reviewing && verified && check.verified ? result?.identity : undefined;
	const current = result && !!consentIdentity && !result.issues.length;
	const checked = !!current && consent === result.identity;
	const changed = current && !!reviewed && reviewed !== consentIdentity;
	const approved = current && (publisher ? checked : !changed);
	const disabled = opening || blocked || sending || !approved;
	useLayoutEffect(() => {
		if (current && !reviewed) pin(result.identity);
	}, [current, consentIdentity, reviewed]);

	useEffect(() => {
		if (!files.length) { setAccess("ready"); return; }
		setAccess("checking");
		// Android accepts local checks as soon as the app resumes, even offline.
		if (background) return;
		let live = true;
		void validateSelection(address, files).then(() => { if (live) setAccess("ready"); },
			() => { if (live) setAccess("expired"); });
		return () => { live = false; };
	}, [fileKey, host.handle, project, origin, background]);
	useEffect(() => () => active.current?.abort(), []);
	useEffect(() => {
		// A click can be queued after the preview renders but before this effect.
		// Compare the latest consent with the reviewed launch before clearing it.
		confirm(saved => saved === consentIdentity ? saved : "");
	}, [consentIdentity]);

	function clearDraft() {
		initialChoice.current = undefined;
		dispose(address, files);
		setFiles(undefined);
		setDraft(undefined);
		rename(undefined);
		change(undefined);
		clear(scope, "type");
		if (origin?.startsWith("published-")) list(published().filter(ref => "published-" + ref !== origin));
	}

	function complete(row: Session, matchedKey?: string) {
		if (latest.current === matchedKey) clearDraft();
		// A late receipt can leave an edited brief for another task. Retire
		// the submitted choices while preserving any edits made since then.
		else if (attempt) {
			const used = settings.approval && settings.approval.harness === attempt.approval?.harness &&
				settings.approval.mode === attempt.approval.mode;
			const usedReviewers = settings.reviewers && rosterKey(settings.reviewers) === attempt.reviewerKey;
			if (used || usedReviewers || settings.autoMerge && attempt.automation?.autoMerge)
				change({ ...settings, autoMerge: attempt.automation?.autoMerge ? undefined : settings.autoMerge,
					reviewers: usedReviewers ? undefined : settings.reviewers,
					approval: used ? undefined : settings.approval });
		}
		remember(undefined);
		nav.replace(taskRoute(row));
		client?.invalidate();
	}

	function recovered(row: Session, matches: boolean, matchedKey?: string) {
		if (matches) complete(row, matchedKey);
		else warn({ row, matchedKey });
	}

	// No confirmation survives navigation. Only read the receipt on reconnect,
	// including when local file descriptors were lost with the process.
	// A retry reuses the ID, but its dispatch invalidates any earlier miss.
	const [dispatches, recordDispatch] = useState(0);
	const lookup = useLive(attempt && !sending && !unverified ? client : undefined, project,
		JSON.stringify([client?.scope, attempt?.id, dispatches, sending]), async (api, signal) => {
			const row = await receipt(api, project, attempt!.id, signal);
			return row ? { row, matches: await confirmAutomation(api, row, attempt!.automation, signal) } : null;
		});
	useEffect(() => {
		if (!attempt || !lookup.value || !lookup.verified || !client || sending) return;
		let live = true;
		const found = lookup.value;
		void digest(draftKey).then(hash => {
			if (!live || client.signal.aborted) return;
			recovered(found.row, found.matches, hash === attempt.draft ? draftKey : undefined);
		});
		return () => { live = false; };
	}, [attempt, lookup.value, lookup.verified, client, sending, draftKey]);
	const missing = lookup.value === null && lookup.verified;
	const receiptOnly = !!attempt && attempt.version !== 2;
	const waiting = !!attempt && (!missing || receiptOnly);

	const incomplete = lookup.error?.body?.code === "CLIENT_REQUEST_INCOMPLETE";
	const missingMessage = receiptOnly
		? "No receipt yet. For launches from an older app, this version can only check the original receipt."
		: "No receipt yet. Retry only the identical request or prepare a separate draft.";

	async function separate() {
		if (!(incomplete || missing) || !attempt || active.current || !writable) return;
		const controller = new AbortController();
		active.current = controller;
		send(true);
		setAside(false);
		try {
			// The checkpoint waits for draft writes before retiring the receipt.
			change({ ...settings, autoReview: undefined, autoMerge: undefined, reviewers: undefined, approval: undefined });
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
		protect(false);
		report("");
		review(false);
		confirm("");
	}

	const checkLaunch = useTaskReview(client, project, !blocked && approved ? consentIdentity : undefined);
	async function start() {
		if (disabled || waiting || !client || !result || active.current) return;
		const controller = new AbortController();
		active.current = controller;
		const { signal } = controller;
		send(true);
		report("");
		let submitted = false;
		let saved = false;
		const id = attempt?.id ?? crypto.randomUUID();
		const finish = async (row: Session, clear: boolean, expected?: Automation) => {
			const matches = await confirmAutomation(client, row, expected, signal);
			if (signal.aborted || client.signal.aborted) return;
			recovered(row, matches, clear ? draftKey : undefined);
		};
		try {
			await checkLaunch(signal, [], async guard => {
				if (attempt) {
					const found = await receipt(client, project, attempt.id, signal);
					if (found) {
						const same = await digest(draftKey) === attempt.draft;
						await finish(found, same, attempt.automation);
						return;
					}
				}
				const fresh = await reviewLaunch(client, address, brief, signal);
				if (fresh.identity !== result.identity || fresh.issues.length ||
					latest.current !== draftKey) {
					confirm("");
					check.refresh();
					refresh();
					report(fresh.policy?.issue || (fresh.policy?.identity !== result.policy?.identity && fresh.policy ?
						"Approval policy changed. Check " + result.policy?.summary + " in Settings." :
						"Launch details changed. " + (fresh.preview?.panel?.active ?
						"Review the updated settings and publisher before starting." : "Choose Edit and review the new settings.")));
					return;
				}
				const body = launchBody(brief, fresh, consent, !!attempt && !attempt.automation);
				const automation = body.autoMerge === undefined ? undefined :
					{ autoReview: body.autoReview ?? fresh.options.defaults.autoReview, autoMerge: body.autoMerge };
				const upload = { scope: address.scope, ids: files.filter(local).map(f => f.id), retained: [] };
				// Keep a pre-policy receipt byte-identical after upgrading the host.
				if (attempt && !attempt.policy) delete body.expectedApprovalMode;
				const policy = fresh.policy!.identity;
				const hash = await digest(JSON.stringify([upload, body]));
				const original = await digest(draftKey);
				if (attempt && (attempt.policy && attempt.policy !== policy || hash !== attempt.hash || attempt.draft && original !== attempt.draft)) {
					review(false);
					confirm("");
					report("This request changed. Restore the original or prepare a separate draft.");
					return;
				}
				if (signal.aborted || client.signal.aborted) return;
				try {
					// Retries must retain the original wire version and omitted fields.
					if (!saved) await commitAttempt(attempt ?? { id, hash, draft: original, version: 2, automation,
						approval: settings.approval, policy, reviewerKey: body.reviewers && settings.reviewers && rosterKey(settings.reviewers) }, signal);
					saved = true;
				} catch {
					confirm("");
					review(false);
					report("Couldn’t save the launch ID. Check device storage and review again.");
					return;
				}
				if (latest.current !== draftKey) throw new StaleWrite("spawnSession");
				const response = await client.write("spawnSession", { ...upload, body: { ...body, clientRequestId: id } }, guard, signal, () => {
					submitted = true;
					recordDispatch(n => n + 1);
				});
				const row = checkTask(response.body.session, project);
				await finish(row, true, automation);
			});
		} catch (cause) {
			if (signal.aborted) return;
			const uncertain = submitted && needsReceipt(cause);
			// Rejecting a retry cannot settle the original launch with a missing receipt.
			if (submitted && !uncertain && !attempt) {
				remember(undefined);
				refresh();
			}
			confirm("");
			review(false);
			report(uncertain ? "Launch unconfirmed. Check the original receipt before retrying." :
				(submitted ? "" : "No launch sent. ") + problem(cause, result.policy?.summary));
		} finally {
			if (saved && !submitted && !attempt) remember(undefined);
			active.current = null;
			send(false);
		}
	}

	const taskSummary = effectiveWorkflow(settings) === implementationRef
		? workflowLabel(settings)
		: types[settings.taskType] + " · " + workflowLabel(settings);
	const settingsError = writable && config.error ? problem(config.error) :
		verified && options && !options.agents.length ? "No Chat agents available. Configure one on Desktop." : "";
	const checkingReceipt = attempt && !missing && !lookup.error;
	const progress = !client || sending || reviewing || unverified ? undefined : checkingReceipt ? "Checking previous launch…" :
		!settingsError && (!verified || worker && policy.checking) ? "Loading settings…" : undefined;
	const notices = <>
		{origin?.startsWith("research-") && <small>Unsent research draft. Select supporting files again if needed.</small>}
		{!phase && !client && <p role="status">Reconnect to review and start.</p>}
		{attempt && !sending && (missing || lookup.error) && <>
			<p role="status">{missing ? missingMessage : lookup.error && problem(lookup.error)}</p>
			<button className="secondary" disabled={!writable || lookup.loading && !lookup.verified} onClick={lookup.refresh}>Check original receipt</button>
			{(incomplete || missing) && <button className="secondary" disabled={!writable} onClick={() => setAside(true)}>
				{incomplete ? "Set aside launch" : "Prepare separate draft"}
			</button>}
		</>}
		{access === "expired" && !background && <DelayedNotice key={fileKey}>
			<TaskWarning>Can’t access attachments. Remove and reselect unavailable files.</TaskWarning>
		</DelayedNotice>}
		{settingsError && <DelayedNotice key={settingsError}><TaskWarning>{settingsError}</TaskWarning></DelayedNotice>}
		{error && !reviewing && <TaskWarning>{error}</TaskWarning>}
	</>;
	return <BriefEditor refresh={() => Promise.all([config.refreshIfIdle(), modes.refreshIfIdle()])} title="New task" label="Task editor" close={nav.back} disabled={sending} notices={notices}
		subtitle={phase || client ? "" : connection(host)} progress={progress} taskType={types[settings.taskType]}
		heading={<WorkTitle mode="direct" scope={scope} title={title} rename={rename} />}
		brief={<DraftField scope={scope} label="Brief" placeholder="What should the agent do?" />}
		attachments={<AttachmentList stack files={files} address={address} disabled={sending} checking={access === "checking"}
			expired={access === "expired"} preview={open} pending={picking} status={pick}
			change={next => { setFiles(next); report(""); }} />}
		settingsSummary={taskSummary + " · Memories " + (settings.useMemories === true ? "On" : "Off")}
		sections={launchSections({ mode: "direct", scope, settings, options, client, memory, policy, settingsError,
			refresh: config.error?.unsupported ? undefined : refresh, change: next => { change(next); report(""); } })}
		edited={() => report("")}
		issue={!settingsError && (invalid?.section || draft.text.trim() || settings.workflowRef || settings.budget) ? invalid : undefined}
		more={hide => <>
			<button className="ghost danger" disabled={!!attempt || picking || sending} onClick={() => { hide(); discard(true); }}><Trash2 />Discard</button>
			<small>Close keeps this draft on your phone.</small>
		</>}
		actions={!receiptOnly && <button aria-label={attempt ? "Review retry" : "Review & start"} disabled={blocked || sending || waiting} onClick={event => {
			protect(event.detail > 0);
			report("");
			confirm("");
			pin("");
			nextReview(n => n + 1);
			review(true);
		}}>
			<ArrowRight />{attempt ? "Review retry" : "Review"}
		</button>}>
		{fix => <>
			{editorOpen && !reviewing && viewer}
			{discarding && <Confirmation title="Discard phone draft?" cancel={() => discard(false)} confirmLabel="Discard"
				confirm={() => { clearDraft(); nav.back(); }}>This removes the brief, settings and selected files from this draft.</Confirmation>}
			{settingAside && (incomplete || missing) && <Confirmation title="Set aside this launch?" cancel={() => setAside(false)}
				confirmLabel="Set aside" disabled={!writable || sending} confirm={() => void separate()}>
				Inspect Tasks on the host first. The original task may still start. This stops checking its receipt and keeps your
				brief and files. PR choices reset for the separate task. Approval policy returns to inheritance. Nothing is sent until you review and start it.
			</Confirmation>}
			{reviewing && <Sheet panel="work-review" dismissDisabled={sending} title="Start this task?" close={close}
				progress={check.loading && !check.verified ? "Preparing review…" : undefined} actions={<>
				<button className="secondary" onClick={close} disabled={sending}>Edit</button>
				<button disabled={disabled || waiting} onClick={() => void start()}><Play aria-hidden />{sending ? "Checking & starting…" :
					attempt ? "Retry identical request" : "Start task"}</button>
			</>}>
				{error && <p role="alert">{error}</p>}
				{changed && !error && !checked && <p role="alert">{publisher ?
					"Launch details changed. Review the settings and confirm the publisher again." :
					"Launch details changed. Choose Edit and review the new settings."}</p>}
				{!writable && <p role="status">Reconnect and review before starting.</p>}
				{check.error && <p role="alert">{problem(check.error)}</p>}
				{result && <WorkSummary review={result} retry={!!attempt} brief={brief} host={host}
					attachments={<AttachmentRows files={files} disabled={sending} preview={file =>
						local(file) && open({ ...address, file: file.id, name: file.name, bytes: file.bytes, mimeType: file.mimeType })} />}>
					{problemField?.section && <button className="secondary" disabled={sending} onClick={() => {
						close();
						fix(problemField);
						refresh();
					}}>Fix {problemField.field} · {problemField.message}</button>}
					<WorkReadiness issues={result.issues} preview={result.preview} checked={checked} disabled={sending || !current}
						consent={value => { confirm(value && current ? result.identity : ""); report(""); }} />
				</WorkSummary>}
				{(check.error || !!result?.issues.length) && <button className="secondary" disabled={!writable || sending}
					onClick={() => { confirm(""); check.refresh(); refresh(); }}>Retry preview</button>}
				{viewer}
			</Sheet>}
			{unverified && <Sheet title="Task started" close={() => complete(unverified.row, unverified.matchedKey)}
				actions={<button onClick={() => complete(unverified.row, unverified.matchedKey)}>Open task</button>}>
				<p role="alert">Couldn’t confirm both PR settings for {unverified.row.id}. Check Task settings before relying on automation.</p>
			</Sheet>}
		</>}
	</BriefEditor>;
}
