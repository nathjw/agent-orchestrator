import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { distinctRouteLabels } from "../../frontend/src/renderer/lib/model-labels";
import { groupBy } from "../../frontend/src/renderer/lib/workflow-activity";
import { HostError, type Conversation, type ModelEffort, type PairedClient, type Session } from "./client";
import { type ChatScope, acceptsMessages, chatWrite, checkDestination, reviewWriteTarget } from "./conversation";
import { SlidersHorizontal, Check } from "lucide-react";
import { useWriteState } from "./discovery";
import { useChatMenu } from "./Header";
import { Sheet } from "./Surface";

type Choice = { value: string; name: string };
type Selection = { model: string; reasoningEffort: string };
type Props = {
	client?: PairedClient; scope: ChatScope; chat: Conversation; row: Session; lead: Session;
	target: string; stale: boolean; closed: boolean;
};

function effortLabel(value: string) {
	return value === "xhigh" ? "Extra high" : value.charAt(0).toUpperCase() + value.slice(1);
}

function modelLabels(values: (Choice & { groupName?: string; group?: string })[]) {
	const routes = distinctRouteLabels(values.map(v => ({ id: v.value, label: v.name })));
	const labels = values.map(v => ({ ...v, name: routes.get(v.value) || v.name || v.value }));
	for (const group of groupBy(labels, v => v.name).values()) {
		if (group.length < 2) continue;
		const source = (v: typeof group[number]) => v.groupName || v.group || v.value.slice(0, Math.max(0, v.value.lastIndexOf("/")));
		for (const [detail, matches] of groupBy(group, source)) {
			for (const v of matches) v.name += " (" + (detail && matches.length === 1 ? detail : v.value) + ")";
		}
	}
	return labels;
}

function choices(view: ModelEffort, model: string) {
	const provider = view.options.find(o => o.id === "model");
	const effort = view.options.find(o => ["effort", "reasoning_effort", "thought_level"].includes(o.id));
	const native = view.models.find(m => model ? m.id === model : m.default);
	const fallback = view.models.find(m => m.default);
	const models = modelLabels(provider ? provider.choices ?? [] : view.models.map(m => ({ value: m.id, name: m.displayName || m.id })));
	if (!provider && fallback) {
		const label = models.find(m => m.value === fallback.id)?.name;
		models.unshift({ value: "", name: "Default · " + label });
	}
	const dependent = model !== view.model && !!(provider || effort);
	const efforts: Choice[] = dependent ? [] : effort ? effort.choices ?? [] : native?.efforts?.length ? [
		...(native.defaultEffort ? [{ value: "", name: "Default · " + effortLabel(native.defaultEffort) }] : []),
		...native.efforts.filter(value => value && value !== "default").map(value => ({ value, name: effortLabel(value) })),
	] : [];
	return { models, efforts, dependent };
}

function summary(view: ModelEffort) {
	const { models, efforts } = choices(view, view.model);
	return [models.find(m => m.value === view.model)?.name || view.model,
		efforts.find(e => e.value === view.reasoningEffort)?.name || view.reasoningEffort].filter(Boolean).join(" · ");
}

function Selector({ label, values, chosen, change, disabled }: {
	label: string; values: Choice[]; chosen: string; change: (value: string) => void; disabled: boolean;
}) {
	return <>
		<label>{label}<select value={chosen} disabled={disabled || !values.length} onChange={e => change(e.target.value)}>
			{!values.some(v => v.value === chosen) && <option disabled value={chosen}>{chosen || (values.length ? "Choose…" : "Unavailable")}</option>}
			{values.map(v => <option key={v.value} value={v.value}>{v.name || v.value}</option>)}
		</select></label>
	</>;
}

function unavailable(chat: Conversation, row: Session, closed: boolean, scope: ChatScope) {
	if (["connecting", "recovering"].includes(chat.controller)) return "The agent is starting. Try again when it’s ready.";
	if (chat.controller === "hibernated") return "The agent is asleep. Check again after it wakes.";
	if (closed || !acceptsMessages(chat)) return "This conversation is read-only.";
	if (scope.kind === "review" && !chat.capabilities?.includes("models")) return "This reviewer doesn’t offer model or effort changes.";
	if (chat.harness && chat.harness !== (scope.reviewer?.harness ?? row.harness)) return "The agent changed. Refresh the conversation.";
	if (!chat.capabilities?.some(cap => cap === "models" || cap === "config_options")) return "This agent doesn’t offer model or effort changes.";
	return "";
}

function checked(view: ModelEffort, chat: Conversation) {
	if (view.conversationId !== chat.conversationId || view.activeBranchId !== chat.activeBranchId ||
		!Array.isArray(view.models) || !Array.isArray(view.options) || !/^[a-f0-9]{64}$/.test(view.revision) ||
		typeof view.model !== "string" || typeof view.reasoningEffort !== "string") throw new Error();
	return view;
}

export function ModelEffortMenu({ client, scope, chat, row, lead, target, closed, stale }: Props) {
	const menu = useChatMenu(true);
	const reply = useRef<HTMLTextAreaElement>(undefined);
	const readiness = useWriteState(client);
	const reason = readiness === "offline" ? "Offline. Reconnect to change settings." : stale ? "Refresh the conversation before changing settings." :
		unavailable(chat, row, closed, scope);
	const [open, show] = useState(false);
	const [view, confirm] = useState<ModelEffort>();
	const [draft, select] = useState<Selection>();
	const [notice, report] = useState("");
	const [saving, save] = useState(false);
	const pending = useRef(false);
	const sessionId = row.id;
	const reviewer = scope.reviewer;
	async function read(api: PairedClient, signal: AbortSignal): Promise<ModelEffort> {
		if (!reviewer) return checked((await api.read("getSessionConversationModelEffort", { sessionId }, signal)).body, chat);
		const { body } = await api.read("listReviewerConversationModels", { reviewId: reviewer.reviewId }, signal);
		if (!Array.isArray(body.models) || !body.selected) throw new Error();
		// Review settings replace the pair. Compare the live catalogue and
		// both selections again before sending either value.
		return { models: body.models, options: [], model: body.selected.model ?? "", fixedModel: false,
			reasoningEffort: body.selected.reasoningEffort ?? "", conversationId: chat.conversationId,
			activeBranchId: chat.activeBranchId, revision: JSON.stringify(body) };
	}
	const visible = open || !!menu.target;
	const [retry, refresh] = useState(0);
	const connection = useRef(client);
	const uncertain = useRef(false);
	const lifetime = useRef<AbortController>(undefined);
	useEffect(() => {
		confirm(undefined);
		select(undefined);
		report("");
		save(false);
		pending.current = false;
		connection.current = client;
		if (!visible || reason || !client) return;
		const controller = new AbortController();
		lifetime.current = controller;
		void read(client, controller.signal).then(body => {
			if (controller.signal.aborted) return;
			confirm(body);
			if (uncertain.current) {
				report("Previous change unconfirmed. Current settings · " + summary(body));
				uncertain.current = false;
			}
		}).catch(error => {
			if (!controller.signal.aborted) report(error instanceof HostError && error.unsupported ?
				"This host doesn’t support model and effort changes." : "Couldn’t check current settings. Refresh to try again.");
		});
		return () => controller.abort();
	}, [visible, client, sessionId, reason, retry]);

	const selection = draft ?? view;
	const available = view && selection && choices(view, selection.model);
	const disabled = saving || !!reason || readiness !== "ready" || connection.current !== client;
	const modelChanged = selection?.model !== view?.model;
	const effortChanged = selection?.reasoningEffort !== view?.reasoningEffort;
	const needsEffort = modelChanged && available && available.efforts.length > 0 &&
		!available.efforts.some(e => e.value === selection?.reasoningEffort);
	const canApply = !!(available && view && !disabled && !needsEffort && (modelChanged || effortChanged));
	async function apply() {
		if (!canApply || pending.current || !client || !view || !selection || !available) return;
		const guard = client.guard(scope.project, [row.id, lead.id]);
		const signal = lifetime.current!.signal;
		pending.current = true;
		save(true);
		report("");
		const body = { revision: view.revision, ...(modelChanged && { model: selection.model }),
			...(effortChanged && !available.dependent && available.efforts.length && { reasoningEffort: selection.reasoningEffort }) };
		try {
			const operation = reviewer ? "setReviewerConversationSettings" : "changeSessionConversationModelEffort";
			const current = await chatWrite(client, scope, lead, signal, guard, operation, async checkedGuard => {
				const latest = await checkDestination(client, scope, signal, chat, lead, row);
				if (unavailable(latest, row, false, scope) || latest.harness !== chat.harness ||
					["config_options", "models"].some(cap => latest.capabilities?.includes(cap) !== chat.capabilities?.includes(cap))) throw new Error();
				const sent = () => { uncertain.current = true; };
				if (reviewer) {
					const fresh = await read(client, signal);
					if (fresh.revision !== view.revision) throw new Error();
					const { model, reasoningEffort } = selection;
					await client.write("setReviewerConversationSettings", {
						...reviewWriteTarget(reviewer, latest), body: { model, reasoningEffort },
					}, checkedGuard, signal, sent);
					return read(client, signal);
				}
				const result = await client.write("changeSessionConversationModelEffort", { sessionId, body }, checkedGuard, signal, sent);
				return checked(result.body, latest);
			});
			if (signal.aborted) return;
			if (current.model !== selection.model || !available.dependent && current.reasoningEffort !== selection.reasoningEffort) throw new Error();
			confirm(current);
			select(undefined);
			uncertain.current = false;
			if (available.dependent && choices(current, current.model).efforts.length) report("Model applied. Review the available effort levels.");
			else show(false);
		} catch (error) {
			if (signal.aborted || client.signal.aborted) return;
			const problem = !uncertain.current || error instanceof HostError && error.status === 409 ?
				"Settings or recipient changed. Review before applying." :
				error instanceof HostError && error.status >= 400 && error.status < 500 ?
					"The host declined this selection." : "Change unconfirmed.";
			confirm(undefined);
			select(undefined);
			try {
				const current = await read(client, signal);
				if (signal.aborted) return;
				confirm(current);
				report(problem + " Current settings · " + (summary(current) || "Default"));
				uncertain.current = false;
			} catch {
				if (!signal.aborted) report("Change unconfirmed. Refresh to check current settings before sending.");
			}
		} finally {
			guard.dispose();
			if (!signal.aborted) {
				pending.current = false;
				save(false);
				client.invalidate();
			}
		}
	}
	const short = view && summary(view) || [chat.settings?.model, chat.settings?.reasoningEffort].filter(Boolean).join(" · ");
	const close = () => { if (!pending.current) show(false); };
	return <>
		{menu.target && createPortal(<button className="ghost model-action" onClick={() => { reply.current = menu.reply; menu.close?.(); show(true); }}>
			<SlidersHorizontal /><span>Model &amp; effort</span><small>{short || reason || notice || (view ? "Unavailable" : "Checking…")}</small>
		</button>, menu.target)}
		{open && <Sheet small returnFocus={reply.current} title="Model & effort" close={close} actions={<div className="model-actions">
			<button className="secondary" onClick={close} disabled={saving}>Cancel</button>
			<button disabled={!canApply} onClick={apply}><Check />Apply</button>
		</div>}>
			{(row.taskParentId || reviewer) && <p><bdi>{target}</bdi></p>}
			{reviewer && <p>Reviewer permissions are fixed.</p>}
			{!reason && view && selection && available && <>
				<Selector label="Model" values={available.models} chosen={selection.model} disabled={disabled || view.fixedModel}
					change={model => {
						const { efforts } = choices(view, model);
						const reasoningEffort = model === view.model ? view.reasoningEffort :
							efforts.some(e => e.value === selection.reasoningEffort) ? selection.reasoningEffort : "";
						select({ model, reasoningEffort });
					}} />
				<Selector label="Effort" values={available.efforts} chosen={selection.reasoningEffort} disabled={disabled}
					change={reasoningEffort => select({ model: selection.model, reasoningEffort })} />
				{view.fixedModel && <p>This transfer requires its verified model.</p>}
				{available.dependent ? <p>Apply the model first to see its effort choices.</p> :
					!available.efforts.length && <p>{available.models.length ? "No effort choices for this model." :
						"This agent doesn’t offer model or effort changes."}</p>}
				<p>Applies to the next reply, including one already queued.</p>
			</>}
			<p role="status">{reason || (saving ? "Checking settings…" : notice || (!view ? "Loading choices…" : readiness !== "ready" ? "Checking connection…" : ""))}</p>
			{!reason && !view && notice && <button className="secondary" onClick={() => refresh(retry + 1)}>Retry</button>}
		</Sheet>}
	</>;
}
