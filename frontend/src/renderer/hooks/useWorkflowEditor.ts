import { skipToken, useMutation, useMutationState, useQuery, useQueryClient } from "@tanstack/react-query";
import { useLayoutEffect, useRef, useState } from "react";
import type { components } from "../../api/schema";
import { diagnostic, technical, type Diagnostic } from "../lib/workflow-diagnostics";
import { apiErrorException } from "../lib/api-error-exception";
import { clientForSessionHost } from "../lib/host-clients";
import {
	draftKey, familyOf, newWorkflow, nextVersion, projectRef, rememberDraft, versionOf, type Catalogue, type Definition, type WorkflowDocument,
} from "../lib/workflow-definitions";
import {
	acknowledge, dirty, identityOf, editFields, openSession, parsed, projection, transact, travel, type EditTarget, type Fields, type Session,
} from "../lib/workflow-session";

type Operation = "validate" | "draft" | "publish" | "parse";
export type WorkflowWrite = { operation: "draft" | "publish"; snapshot: Session };
type Preview = components["schemas"]["WorkflowPreview"];
export type EditorProps = {
	hostId: string;
	projectId: string;
	catalogue: Catalogue;
	document: WorkflowDocument;
	connection?: number;
};

export function useWorkflowEditor({ hostId, projectId, catalogue, connection, document: opened }: EditorProps) {
	const cache = useQueryClient();
	const key = draftKey(hostId, projectId);
	const [session, render] = useState(() => openSession(opened));
	const latest = useRef(session);
	const generation = useRef(0);
	const mounted = useRef(false);
	const typing = useRef<EventTarget | null>(null);
	const [failure, setFailure] = useState("");
	const [detail, setDetail] = useState("");
	const [issue, setIssue] = useState<Diagnostic>();
	function report(error: unknown) {
		setFailure("Couldn’t complete the request. Check the details and try again.");
		setDetail(technical((error as Error).message || "Could not reach the host."));
		setIssue(diagnostic(error));
	}
	const [validated, setValidated] = useState<{ result: Preview; catalogue: Catalogue }>();
	const [reading, setReading] = useState<Operation>();
	const readOnly = session.definition.published || !!session.example;
	const original = catalogue.definitions.find((item) => item.ref === session.base);
	const preview = validated?.catalogue === catalogue ? validated.result : undefined;
	const remote = catalogue.definitions.find((d) => d.ref === session.definition.ref);
	const { data: local = [] } = useQuery<WorkflowDocument[]>({ queryKey: key, queryFn: skipToken, gcTime: Infinity });
	const pending = useMutationState({
		filters: { mutationKey: key, status: "pending" },
		select: mutation => (mutation.state.variables as WorkflowWrite).snapshot,
	});
	const ref = session.definition.ref;
	const id = familyOf(ref);
	const siblings = catalogue.definitions.filter(d => familyOf(d.ref) === id);
	const taken = [...catalogue.definitions.map(d => d.ref), ...local.map(d => d.definition.ref),
		...pending.map(d => d.definition.ref), ...catalogue.retired ?? [], ...catalogue.reserved ?? []];
	const next = nextVersion(ref, taken);
	const historic = siblings.some(d => d.published && versionOf(d.ref) > versionOf(ref));
	const drafts: WorkflowDocument[] = local.filter(d => familyOf(d.definition.ref) === id &&
		(!("past" in d) || dirty(d) || d.conflict || siblings.some(r =>
			!r.published && r.ref === d.definition.ref && r.revision === d.definition.revision)));
	for (const definition of siblings) {
		if (!definition.published && !drafts.some(d => d.definition.ref === definition.ref))
			drafts.push({ definition });
	}
	// Reload keeps the losing buffer in Drafts. It cannot write the host's
	// newer revision and must not prevent the reloaded document from doing so.
	const localConflict = !readOnly && local.some(d => d.localId !== session.localId &&
		d.definition.ref === ref && (!("past" in d) || dirty(d) || d.conflict) &&
		!(session.saved?.ref === ref && session.saved.revision > d.definition.revision));
	const conflict = session.conflict || (!readOnly && remote &&
		(remote.published || remote.revision > session.definition.revision) ? remote.ref : undefined);
	const retired = catalogue.retired?.includes(id) || catalogue.reserved?.includes(ref);
	const moving = !readOnly && session.saved && session.saved.ref !== ref ? session.saved : undefined;

	useLayoutEffect(() => {
		mounted.current = true;
		return () => { mounted.current = false; };
	}, []);

	function store(next: Session) {
		latest.current = next;
		if (!next.example && !next.definition.published) rememberDraft(cache, key, next);
		if (mounted.current) render(next);
	}

	function invalidate(endTyping = true) {
		generation.current++;
		setValidated(undefined);
		setReading(undefined);
		setFailure("");
		setDetail("");
		setIssue(undefined);
		if (endTyping) typing.current = null;
	}

	useLayoutEffect(() => {
		invalidate();
	}, [hostId, projectId, connection, catalogue]);

	function change(next: Session) {
		if (readOnly) return;
		invalidate(false);
		store(next);
	}

	// A field's continuous typing is a single document transaction. Its
	// native undo stack still handles shortcuts while the caret is inside.
	function mergeTyping() {
		const active = document.activeElement;
		const merge = active != null && active === typing.current;
		typing.current = active instanceof HTMLTextAreaElement ||
			(active instanceof HTMLInputElement && ["text", "number"].includes(active.type)) ? active : null;
		return merge;
	}

	function replace(next: WorkflowDocument) {
		invalidate();
		store(openSession(next));
	}

	function freshVersion(destination = next) {
		if (!destination || !conflict || write.isPending) return;
		const doc = projection(session.definition.document);
		if (!doc) return;
		// The contested draft belongs to another writer. Keep this buffer
		// and its history but never move or borrow the other writer's token.
		const detached = session.saved?.ref === conflict ? { ...session, saved: undefined, base: session.sourceRef } : session;
		change(editFields(detached, { ...doc, id: destination }));
	}

	async function refresh() {
		const queryKey = ["workflow-catalogue", hostId, projectId];
		cache.removeQueries({ queryKey, type: "inactive" });
		await cache.invalidateQueries({ queryKey });
	}

	function post(operation: Operation, snapshot: Session) {
		return clientForSessionHost(hostId).POST(
			"/api/v1/projects/{projectId}/workflows", {
				params: { path: { projectId } },
				body: {
					operation,
					moveFrom: (operation === "draft" || operation === "publish") && snapshot.saved &&
						snapshot.saved.ref !== snapshot.definition.ref
						? { ref: snapshot.saved.ref, revision: snapshot.saved.revision, generation: snapshot.saved.family?.generation ?? 0 } : undefined,
					// A broken draft cannot provide a semantic comparison.
					base: original?.document || projection(original?.source) ? snapshot.base : undefined,
					// Only an explicit choice in the editor can give up pending creation details.
					definition: { ...snapshot.definition, document: undefined },
				},
			},
		);
	}

	async function request(operation: Operation, snapshot: Session) {
		const { data, error } = await post(operation, snapshot);
		if (error || !data) throw apiErrorException(error);
		return data;
	}

	async function draftTarget(snapshot: Session) {
		const { definition } = snapshot;
		if (definition.document) return snapshot;

		// After an unsaved rename, raw text may name the acknowledged draft
		// again. Resolve the ID without switching modes or replacing the text.
		const { data, error, response } = await post("parse", snapshot);
		if (data) return parsed(snapshot, data.definition);
		// A rejected import can still be saved under the provisional ID.
		// Transport failures must leave the write for an explicit retry.
		if (response.status === 409) return snapshot;
		throw apiErrorException(error);
	}

	// Keep writes observable to the gallery even after navigating away.
	const write = useMutation({
		mutationKey: [...key, session.localId],
		networkMode: "always",
		retry: false,
		mutationFn: async ({ operation, snapshot }: WorkflowWrite) => {
			let target = snapshot;
			try {
				if (operation === "draft") {
					target = await draftTarget(snapshot);
					if (target.definition.ref !== snapshot.definition.ref) {
						if (latest.current.definition === snapshot.definition) {
							store({ ...target, selection: latest.current.selection });
							if (mounted.current) setFailure("Review the imported ID before saving to " + target.definition.ref + ".");
						}
						return;
					}
					// Parsing raw YAML is a separate request. Don't start a write
					// after the editor has left this host, connection or project.
					if (!mounted.current || latest.current.localId !== snapshot.localId) return;
				}
				const { definition } = await request(operation, target);
				if (definition.ref !== target.definition.ref || definition.published !== (operation === "publish") ||
					!Number.isSafeInteger(definition.revision) || definition.revision <= target.definition.revision) throw new Error("Unexpected save response. Check the host before retrying.");
				if (definition.published) {
					cache.setQueryData<WorkflowDocument[]>(key, (items) =>
						items?.filter((item) => item.localId !== snapshot.localId));
				}
				store(acknowledge(latest.current, definition, snapshot.definition));
				await refresh();
			} catch (error) {
				const message = (error as Error).message;
				if (mounted.current && latest.current.localId === snapshot.localId) {
					if (latest.current.definition === snapshot.definition) report(error);
					else if (operation === "draft") {
						// The write still failed, but its field locations describe an older document.
						setFailure("Couldn’t save the draft. Your latest edits are still here. Try saving again.");
						setDetail(diagnostic(error) ? "" : technical(message));
						setIssue(undefined);
					}
				}
				if (/revision changed|already published|workflow changed/i.test(message)) {
					const ref = /workflow changed/i.test(message) && target.saved ? target.saved.ref : target.definition.ref;
					if (latest.current.definition.ref === snapshot.definition.ref)
						store({ ...latest.current, conflict: ref });
					await refresh();
				} else if (target.definition.initialDetails) {
					// A sibling may have created the family after the last catalogue read.
					await refresh();
				}
			}
		},
	});

	async function submit(operation: Operation) {
		if (write.isPending || (operation === "publish" && (!preview || conflict || preview.issues?.length))) return;
		invalidate();
		if (operation === "publish" || operation === "draft") {
			write.mutate({ operation, snapshot: latest.current });
			return;
		}
		const ticket = generation.current;
		setReading(operation);
		try {
			const data = await request(operation, latest.current);
			if (ticket !== generation.current || !mounted.current) return;
			if (!projection(data.definition.document)) throw new Error("The host did not return a parsed workflow.");
			const next = parsed(latest.current, data.definition);
			store({ ...next, yaml: operation === "parse" ? false : next.yaml });
			if (operation === "validate") setValidated({ result: data, catalogue });
		} catch (error) {
			if (ticket === generation.current && mounted.current) report(error);
		} finally {
			if (ticket === generation.current && mounted.current) setReading(undefined);
		}
	}

	return {
		session, readOnly, original, conflict, preview, failure, detail, issue, reading, submit,
		restoreLink: async (doc: Fields, selection: string) => {
			if (readOnly || write.isPending || session !== latest.current) return;
			const ticket = ++generation.current;
			const proposed = editFields(session, doc, false, selection);
			setReading("validate");
			try {
				const data = await request("validate", proposed);
				if (!mounted.current || ticket !== generation.current || latest.current !== session) return;
				if (data.definition.ref !== proposed.definition.ref || !data.definition.document || data.issues?.length ||
					identityOf(projection(data.definition.document) ?? {}) !== identityOf(doc)) {
					throw new Error("The earlier version could not be confirmed. Your draft is unchanged.");
				}
				change(parsed(proposed, data.definition));
				setValidated({ result: data, catalogue });
			} catch (error) {
				if (mounted.current && ticket === generation.current && latest.current === session) {
					setIssue(undefined);
					setDetail(error instanceof Error ? technical(error.message) : "");
					setFailure("Could not confirm the earlier version. Check the library and validate again. Your draft is unchanged.");
				}
			} finally {
				if (mounted.current && ticket === generation.current) setReading(undefined);
			}
		},
		writing: write.isPending ? write.variables.operation : undefined,
		unsaved: dirty(session),
		endTyping: () => { typing.current = null; },
		select: (selection: string) => store({ ...latest.current, selection }),
		edit: (doc: Fields, target?: EditTarget) => {
			const merge = (!target || target.inPlace) && mergeTyping();
			change(editFields(latest.current, doc, merge, target?.selection));
		},
		update: (definition: Definition) => change(transact(latest.current, definition, mergeTyping())),
		history: (redo: boolean) => { invalidate(); store(travel(latest.current, redo)); },
		mode: (yaml: boolean) => {
			if (!yaml && !session.definition.document) return void submit("parse");
			if (reading === "parse") invalidate();
			store({ ...latest.current, yaml });
		},
		next, historic, drafts, moving, retired, localConflict, freshVersion,
		busy: (draft: WorkflowDocument) => pending.some(d => d.localId === draft.localId || d.definition.ref === draft.definition.ref),
		resume: replace,
		suggestId: (name: string) => projectRef(name, taken),
		create: (destination: string, name?: string) => {
			if (!readOnly || !session.definition.document || taken.includes(destination)) return;
			replace(newWorkflow(destination, session.definition, name));
		},
		reload: async () => {
			invalidate();
			const ticket = generation.current;
			const queryKey = ["workflow-catalogue", hostId, projectId];
			const exact = connection === undefined ? queryKey : [...queryKey, connection];
			await cache.refetchQueries({ queryKey: exact, exact: true });
			if (!mounted.current || generation.current !== ticket) return;
			const state = cache.getQueryState<Catalogue>(exact);
			const current = state?.data?.definitions.find((d) => d.ref === conflict);
			if (state?.status === "success" && current) replace({ definition: current });
			else setFailure("Could not reload this draft. Check the host and retry.");
		},
	};
}
