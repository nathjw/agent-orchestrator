import { useEffect, useRef, useState } from "react";
import { Link } from "@tanstack/react-router";
import { useCatalogue, useTaskTypes, useWorkflowConnection } from "../hooks/useTaskTypes";
import { newChatDraftScope, writeChatComposerText } from "../lib/chat-drafts";
import { clientForSessionHost } from "../lib/host-clients";
import { recoveryScope, saveRunDraft } from "../lib/workflow-recovery";
import type { Run } from "../lib/workflow-run";
import { useUiStore } from "../stores/ui-store";
import { workflowChoices } from "../lib/workflow-choices";
import { briefingDocument } from "./WorkflowBriefing";
import { stagedAttachmentParts } from "./chat/messageAttachments";

export function WorkflowRecovery({ run, hostId, projectId, id }: {
	run: Run; hostId: string; projectId: string; id: string;
}) {
	if (run.item) return <Link className="wr-link" to="/host/$hostId/project/$projectId/queue"
		params={{ hostId, projectId }} search={{ item: run.item }}>Open work item</Link>;
	return <DraftActions hostId={hostId} projectId={projectId} id={id} run={run} />;
}

function DraftActions({ run, hostId, projectId, id }: {
	run: Run; hostId: string; projectId: string; id: string;
}) {
	const types = useTaskTypes(hostId, true, projectId);
	const catalogue = useCatalogue(hostId, projectId);
	const connection = useWorkflowConnection(hostId);
	const request = useRef<AbortController | undefined>(undefined);
	const [busy, setBusy] = useState(false);
	const [error, setError] = useState("");
	const refs = types.data?.find(t => t.type === "planning")?.workflowRefs;
	const available = refs?.filter(ref => catalogue.data?.definitions.some(d =>
		d.ref === ref && d.published && !d.family?.archived)) ?? [];
	const same = run.workflowRef && available.includes(run.workflowRef);
	const choices = workflowChoices(catalogue.data?.definitions ?? [], d =>
		available.includes(d.ref) && !d.inspectionIssue ? {} : undefined);
	const requiresFiles = run.exit?.kind === "empty_files" || choices.byRef.get(run.workflowRef ?? "")?.definition.requiresSourceFiles;
	const alternatives = choices.families.map(f => f.best).filter(row => catalogue.data?.launchChecks && row.ref !== run.workflowRef &&
		!row.definition.requiresSourceFiles && briefingDocument(row.definition));
	const scope = JSON.stringify(available);
	const examples = catalogue.data?.launchChecks && catalogue.data.examples?.some(d => !d.requiresSourceFiles && briefingDocument(d));
	useEffect(() => {
		setBusy(false);
		return () => { request.current?.abort(); request.current = undefined; };
	}, [hostId, projectId, connection, id, run.run, run.epoch, run.snapshot, run.workflowRef, scope]);

	async function recover(ref?: string) {
		if (request.current) return;
		const controller = new AbortController();
		request.current = controller;
		setBusy(true);
		setError("");
		try {
			const { data, error } = await clientForSessionHost(hostId).GET("/api/v1/sessions/{sessionId}/workflow/run", {
				signal: controller.signal, params: { path: { sessionId: id }, query: { draftFor: run.run, knownSnapshot: run.snapshot } },
			});
			if (controller.signal.aborted) return;
			if (error || !data || data.run !== run.run || data.epoch !== run.epoch || data.snapshot !== run.snapshot ||
				!data.currentEpoch || data.active || data.item || data.lifecycle !== "open" || data.exit?.kind !== run.exit?.kind) {
				setError("Check the current run and your access before opening a draft.");
				return;
			}
			const draftId = crypto.randomUUID();
			const scope = newChatDraftScope(recoveryScope(hostId, projectId, draftId));
			// Staged attachments belong to the original workspace, even when
			// the host received no workflow input files for that launch.
			const { body: question } = stagedAttachmentParts(data.draftQuestion ?? "");
			const recovery = { draftId, ref, missing: !question };
			if (!saveRunDraft(hostId, projectId, recovery) || (question && !writeChatComposerText(scope, question).ok)) {
				setError("Couldn’t save the new draft. Check local storage.");
				return;
			}
			useUiStore.getState().requestNewTask(projectId, hostId, { recovery });
		} catch {
			if (!controller.signal.aborted) setError("Reconnect to the original host and try again.");
		} finally {
			if (request.current === controller) {
				request.current = undefined;
				setBusy(false);
			}
		}
	}
	if ((!available.length && !examples) || types.isError || catalogue.isError || !refs) return null;
	return <div className="wr-recovery">
		{same && <button type="button" disabled={busy} onClick={() => recover(run.workflowRef)}>{requiresFiles ? "Add documents" : "Try again in a new draft"}</button>}
		{alternatives.map(row => <button key={row.ref} type="button" disabled={busy} onClick={() => recover(row.ref)}>
			Use {row.name} · {row.ref} · Files optional
		</button>)}
		{(examples || available.some(ref => ref !== run.workflowRef)) && <button type="button" disabled={busy} onClick={() => recover()}>Choose another workflow</button>}
		{examples && !alternatives.length && requiresFiles && <p>For a question alone, choose another workflow and browse examples in the draft. Create and publish a project copy first.</p>}
		<p>Opens a new unsent draft. Files from the original task stay there.</p>
		{error && <p role="alert">{error}</p>}
	</div>;
}
