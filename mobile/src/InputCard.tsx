import { CircleHelp, ListChecks, ShieldQuestion } from "lucide-react";
import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { conversationPageLimit, HostError, type Conversation, type PairedClient, type Session } from "./client";
import { reviewTarget } from "./reviewers";
import { type ChatScope, acceptsMessages, activeTurn, chatWrite, checkDestination, identity, readPage, type Activity } from "./conversation";
import { agent, instance, title } from "./discovery";
import { permission, question, string, validate, type Answer, type Answers, type Field } from "./interaction";
import { Sheet } from "./Surface";
import { useClearView, useCommitView, useView } from "./Workspace";

interface Draft {
	values: Answers;
	focus?: string;
	selection?: [number, number];
}
type Drafts = Record<string, Draft>;
type Receipt = { key: string; text: string; unconfirmed?: boolean };

function receiptScope(lead: Session, row: Session, item: Activity, owner?: string) {
	return { project: row.projectId ?? "", instance: instance(lead), agent: owner ?? instance(row), form: "receipt", version: item.id };
}

export function requestKey(chat: Conversation, item: Activity) {
	return JSON.stringify([identity(chat), item.turnId, item.activityKind, item.id, item.requestId, item.revision]);
}

export function useAnswers(lead: Session, row: Session, chat: Conversation, verified: boolean, owner?: string) {
	const scope = { project: lead.projectId ?? "", instance: instance(lead), agent: owner ?? instance(row), form: "questions" };
	const [drafts, save, latest] = useView<Drafts>(scope, "answers", {});
	const clear = useClearView();
	// A settled request can be inside a closed step group on the first read.
	// Resolution advances the revision. A missing page never proves settlement.
	useEffect(() => {
		if (!verified) return;
		for (const item of chat.activities) {
			if (item.activityKind !== "user_input" && item.activityKind !== "approval" ||
				!["resolved", "completed", "failed", "cancelled"].includes(item.status)) continue;
			clear<Receipt>(receiptScope(lead, row, item, owner), "status", saved => {
				let revision: number;
				try { revision = JSON.parse(saved.key)[5]; } catch { return false; }
				return Number.isSafeInteger(revision) && revision <= item.revision &&
					saved.key === requestKey(chat, { ...item, revision });
			});
		}
	}, [chat, verified]);
	const pending = new Set(chat.activities.filter(a => a.status === "pending").map(a => requestKey(chat, a)));
	function update(key: string, draft?: Draft) {
		const next = { ...latest() };
		if (draft) next[key] = draft;
		else delete next[key];
		save(Object.keys(next).length ? next : undefined);
	}
	const previous = Object.entries(drafts).map(([key, draft]) => {
		if (pending.has(key)) return null;
		const text = Object.entries(draft.values).map(([name, value]) => name + " · " + value).join("\n");
		return text && <section className="request" key={key}>
			<strong>Earlier answer · Request changed or closed</strong>
			<label>Select to copy<textarea readOnly value={text} onFocus={e => e.currentTarget.select()} /></label>
			<button className="secondary" onClick={() => update(key)}>Discard earlier answer</button>
		</section>;
	});
	return { drafts, update, previous, scope };
}

function AnswerField({ field, draft, edit, prompt }: {
	field: Field; draft: Draft; edit: (next: Draft) => void; prompt: string;
}) {
	const id = useId();
	const ref = useRef<HTMLTextAreaElement>(null);
	const { name, label, boolean, multiple, hint } = field;
	const value = draft.values[name];
	useLayoutEffect(() => {
		if (ref.current && draft.focus === name && draft.selection) {
			ref.current.setSelectionRange(...draft.selection);
		}
	}, []);
	useLayoutEffect(() => {
		const el = ref.current;
		if (!el) return;
		const capture = () => {
			if (document.activeElement === el && (draft.selection?.[0] !== el.selectionStart || draft.selection[1] !== el.selectionEnd))
				change(el.value, [el.selectionStart, el.selectionEnd]);
		};
		el.addEventListener("select", capture);
		return () => el.removeEventListener("select", capture);
	});
	function change(answer: Answer, selection?: [number, number]) {
		edit({ values: { ...draft.values, [name]: answer }, focus: name, selection });
	}
	const options = boolean ? [{ value: "yes", label: "Yes" }, { value: "no", label: "No" }] : field.options;
	const selected = Array.isArray(value) ? value : [];
	return <fieldset>
		<legend>{label}{field.required && " · Required"}</legend>
		{hint && hint !== label && hint !== prompt && <p>{hint}</p>}
		{options ? options.map(o => {
			const option = boolean ? o.value === "yes" : o.value;
			const checked = multiple ? selected.includes(o.value) : option === value;
			return <label className="choice" key={o.value}>
				<input type={multiple ? "checkbox" : "radio"} name={id} checked={checked}
					onChange={() => change(!multiple ? option : checked ? selected.filter(v => v !== o.value) : [...selected, o.value])} />
				<span>{o.label}<small>{o.hint}</small></span>
			</label>;
		}) : <textarea ref={ref} aria-label={label} aria-required={field.required} autoComplete="off"
			maxLength={Math.min(65536, field.max)} value={typeof value === "string" ? value : ""}
			onChange={({ currentTarget: el }) => change(el.value, [el.selectionStart, el.selectionEnd])}
			onSelect={({ currentTarget: el }) => change(el.value, [el.selectionStart, el.selectionEnd])} />}
		{options && !multiple && (!field.required || field.other) && value !== undefined &&
			<button className="ghost" onClick={() => {
				const values = { ...draft.values };
				delete values[name];
				edit({ values });
			}}>Clear {label}</button>}
	</fieldset>;
}

interface Props {
	item: Activity; chat: Conversation; lead: Session; row: Session; client?: PairedClient;
	scope: ChatScope; enabled: boolean; answers: ReturnType<typeof useAnswers>;
}

export function InputCard({ item, chat, lead, row, client, scope, enabled, answers }: Props) {
	const key = requestKey(chat, item);
	const detail = item.detail;
	const turn = activeTurn(chat);
	const reviewed = JSON.stringify([key, turn?.providerTurnId, item.sequence, item.summary, detail]);
	const prompt = string(detail?.message) ?? item.summary;
	const approval = item.activityKind === "approval";
	const fields = approval ? undefined : question(detail);
	const access = approval ? permission(detail) : undefined;
	const [expanded, expand] = useView({ ...answers.scope, version: key }, "answerOpen", false);
	const draft = answers.drafts[key] ?? { values: {} };
	const [review, setReview] = useState<{ id?: string; client: PairedClient; detail: string; answer?: Answers }>();
	const [error, report] = useState("");
	const [busy, setBusy] = useState(false);
	const { reviewer } = scope;
	const status = receiptScope(lead, row, item, reviewer && scope.instance);
	const [saved, saveReceipt, latestReceipt] = useView<Receipt | undefined>(status, "status", undefined);
	const commit = useCommitView<Receipt>(status, "status");
	const receipt = saved?.key === key ? saved.text : undefined;
	function setReceipt(text?: string) {
		if (latestReceipt()?.key === key) saveReceipt(text ? { key, text } : undefined);
	}
	const attempt = useRef<AbortController | undefined>(undefined);
	const pending = item.status === "pending";
	const current = pending && !chat.turnsDeferred && chat.controller === "busy" && !!item.requestId && !!chat.conversationId && !!item.turnId &&
		item.turnId === turn?.id && Number.isSafeInteger(item.revision);
	useLayoutEffect(() => () => attempt.current?.abort(), [client, reviewed, current]);
	function offersResponse({ reviewId, capabilities }: Conversation) {
		if (!reviewer) return true;
		if (reviewId !== reviewer.reviewId || !capabilities) return false;
		if (approval) return capabilities.includes("approvals");
		// ACP exposes supported form questions as user_input activities under elicitation.
		return capabilities.includes("user_input") || (!!fields && capabilities.includes("elicitation"));
	}
	const offered = offersResponse(chat);
	const eligible = current && offered && !busy && !receipt;
	const allowed = enabled && eligible;
	const reviewing = eligible && review && review.client === client && review.detail === reviewed;
	const decision = reviewing ? access?.decisions.find(d => d.id === review.id) : undefined;
	const answer = reviewing && fields && review.answer;
	useEffect(() => {
		// A first tap can arrive before the mount effect runs. Only discard
		// the review this render actually saw become invalid.
		if (review && !decision && !answer) setReview(current => current === review ? undefined : current);
	}, [review, decision?.id, answer]);
	const context = reviewer ? <small>{reviewTarget(reviewer)}</small> : <small>{title(lead)} · {lead.id}{row.taskParentId ? <><br />Child · {agent(row)} · {title(row)} · {row.id}</> :
		" · " + agent(row)}</small>;
	const evidence = access?.input && <pre tabIndex={0}>{JSON.stringify(access.input, null, 2)}</pre>;
	const action = access && <>
		<strong>{access.tool}</strong>
		<pre tabIndex={0}>{access.command}</pre>
		<small>Working directory</small><code className="working-directory">{access.cwd}</code>
		{access.reason && <p>{access.reason}</p>}
		{evidence && <details><summary>Tool input</summary>{evidence}</details>}
	</>;
	function reviewAnswer() {
		if (!client || !allowed || !fields) return;
		const result = validate(fields, draft.values);
		if (result.errors.length) { report(result.errors.join(" ")); return; }
		report("");
		setReview({ client, detail: reviewed, answer: result.content });
	}
	async function submit() {
		if (!client?.writable || !allowed || attempt.current || !item.requestId || (!answer && !decision)) return;
		const result = answer && fields ? validate(fields, answer) : undefined;
		if (result?.errors.length) { report(result.errors.join(" ")); return; }
		const guard = client.guard(scope.project, [row.id, lead.id]);
		const controller = new AbortController();
		attempt.current = controller;
		setBusy(true);
		setReview(undefined);
		report("");
		let dispatched = false;
		const sent = () => { dispatched = true; };
		try {
			const target = { requestId: item.requestId, expected: {
				conversationId: chat.conversationId, activityId: item.id, revision: item.revision } };
			await commit({ key, unconfirmed: true, text: "Receipt unconfirmed. Check the current request before trying again." }, controller.signal);
			await chatWrite(client, scope, lead, controller.signal, guard, "request", async checked => {
				const fresh = await checkDestination(client, scope, controller.signal, chat, lead);
				// Queued messages can push the blocked turn's request out of the live page.
				const page = fresh.hasMoreBefore && item.sequence < (fresh.oldestSequence ?? 0)
					? await readPage(client, row.id, controller.signal, item.sequence + 1, reviewer) : fresh;
				const actual = page.activities.find(a => requestKey(page, a) === key);
				if (!actual || actual.bodyRef || actual.metadataRef || actual.desktopDetails || actual.sequence !== item.sequence || actual.status !== "pending" ||
					fresh.turnsDeferred || page.turnsDeferred || !acceptsMessages(fresh) || !acceptsMessages(page) ||
					fresh.controller !== "busy" || actual.turnId !== activeTurn(fresh)?.id ||
					page.controller !== "busy" || actual.turnId !== activeTurn(page)?.id ||
					activeTurn(fresh)?.providerTurnId !== turn?.providerTurnId || activeTurn(page)?.providerTurnId !== turn?.providerTurnId ||
					actual.summary !== item.summary || JSON.stringify(actual.detail) !== JSON.stringify(detail))
					throw new HostError("request", 409);
				if (reviewer) {
					if (!offersResponse(fresh)) throw new HostError("request", 409);
					const reviewId = reviewer.reviewId;
					if (decision) await client.write("resolveReviewerConversationApproval", { reviewId, ...target, decisionId: decision.id }, checked, controller.signal, sent);
					else await client.write("resolveReviewerConversationInput", { reviewId, ...target, content: result!.content }, checked, controller.signal, sent);
				} else if (decision) await client.write("resolveSessionConversationApproval", { sessionId: row.id, ...target, decisionId: decision.id }, checked, controller.signal, sent);
				else await client.write("resolveSessionConversationInput", { sessionId: row.id, ...target, content: result!.content }, checked, controller.signal, sent);
			});
			setReceipt("Host accepted your response. Refreshing…");
			if (result) answers.update(key);
		} catch (cause) {
			if (!dispatched && conversationPageLimit(cause)) {
				setReceipt(undefined);
				report("Couldn’t verify this request. Refresh and review it again.");
			} else if (cause instanceof HostError && (cause.unsupported || cause.status >= 400 && cause.status < 500 || cause.failure === "STALE")) {
				setReceipt(undefined);
				report(cause.unsupported ? "Host can’t resolve this request. Update AO or use Desktop." :
					cause.status === 403 ? "Permission denied by host." : "Request changed or refused. Check the current conversation.");
			} else if (!dispatched) {
				setReceipt(undefined);
				report("Couldn’t verify this request. Reconnect and check the host.");
			}
		} finally {
			guard.dispose();
			attempt.current = undefined;
			setBusy(false);
			if (!client.signal.aborted) client.invalidate();
		}
	}
	const by = string(detail?.resolvedBy) ?? string(detail?.decisionSource);
	if (!pending) return <section className="request">
		<strong>{prompt}</strong>
		<small>{string(detail?.decision) ?? string(detail?.action) ?? item.status}{by && " · " + by}</small>
		{!!detail?.content && <details><summary>View answer</summary><pre>{JSON.stringify(detail.content, null, 2)}</pre></details>}
	</section>;
	return <section className="request pending" aria-label={approval ? "Permission request" : "Agent question"}>
		<small className="attention">{approval ? <><ShieldQuestion />Permission needed</> : <><CircleHelp />Answer needed</>}</small>
		{row.taskParentId && context}
		<strong>{prompt}</strong>
		{!offered ? <p>This host doesn’t offer verified reviewer responses. Check Desktop.</p> : !current ? <p>This request can’t be verified. Check Desktop.</p> :
			!fields && !access ? <p>{approval ? "Unsupported permission or incomplete scope." :
				"Unsupported question format."} Review on Desktop. This request stays pending.</p> : <>
				{fields && !expanded && !receipt && <button onClick={() => expand(true)}><ListChecks />Choose answer</button>}
				{fields && (expanded || !!receipt) && <>
					<fieldset className="answer-fields" disabled={busy || !!receipt}>
						{fields.map(field => <AnswerField key={field.name} field={field} draft={draft} prompt={prompt}
							edit={next => { answers.update(key, next); report(""); }} />)}
					</fieldset>
					<button disabled={!allowed} onClick={reviewAnswer}>Review answer</button>
					{answer && <Sheet title="Review answer" close={() => setReview(undefined)} small>
						{context}<strong>{prompt}</strong>
						{fields.map(({ name, label, options }) => {
							const value = answer[name];
							if (value === undefined) return null;
							const choices = Array.isArray(value) ? value : [value];
							return <div key={name}><small>{label}</small>
								{choices.map(choice => <p key={String(choice)} className="answer-summary">
									{typeof choice === "boolean" ? choice ? "Yes" : "No" :
										options?.find(option => option.value === choice)?.label ?? choice}
								</p>)}
							</div>;
						})}
						<button disabled={!allowed} onClick={submit}>Send answer</button>
					</Sheet>}
				</>}
				{action}
				{access && <div className="actions">{access.decisions.map(option =>
					<button key={option.id} className={option.allow ? "" : "danger"} disabled={!allowed}
						onClick={() => client && setReview({ id: option.id, client, detail: reviewed })}>{option.label}</button>)}</div>}
				{decision && <Sheet title={decision.label + "?"} close={() => setReview(undefined)} small>
					{context}{action}<p>This applies only to the displayed request.</p>
					<button disabled={!allowed} onClick={submit}>{decision.label}</button>
				</Sheet>}
			</>}
		{receipt && !busy && <p role="status">{receipt}</p>}
		{receipt && !busy && <button className="secondary" disabled={!enabled} onClick={() => {
			setReceipt(undefined); client?.invalidate();
		}}>Check request again</button>}
		{error && <p role="alert">{error}</p>}
	</section>;
}
