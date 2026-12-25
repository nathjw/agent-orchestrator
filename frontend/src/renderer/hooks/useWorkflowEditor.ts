import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useLayoutEffect, useRef, useState } from "react";
import type { components } from "../../api/schema";
import { apiErrorException } from "../lib/api-error-exception";
import { clientForSessionHost } from "../lib/host-clients";
import {
	draftKey, newWorkflow, rememberDraft, type Catalogue, type Definition, type WorkflowDocument,
} from "../lib/workflow-definitions";
import {
	acknowledge, dirty, editFields, openSession, parsed, projection, transact, travel, type EditTarget, type Fields, type Session,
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
	const [validated, setValidated] = useState<{ result: Preview; catalogue: Catalogue }>();
	const [reading, setReading] = useState<Operation>();
	const readOnly = session.definition.published || !!session.example;
	const original = catalogue.definitions.find((item) => item.ref === session.base);
	const preview = validated?.catalogue === catalogue ? validated.result : undefined;
	const remote = catalogue.definitions.find((d) => d.ref === session.definition.ref);
	const conflict = session.conflict || (!readOnly && remote &&
		(remote.published || remote.revision > session.definition.revision) ? remote.ref : undefined);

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
		if (endTyping) typing.current = null;
	}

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

	function copy(d: Definition) {
		const local = cache.getQueryData<WorkflowDocument[]>(key) ?? [];
		replace(newWorkflow([...catalogue.definitions.map((item) => item.ref),
			...local.map((item) => item.definition.ref)], d));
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
		const { definition, saved } = snapshot;
		if (definition.document || !saved || definition.ref === saved.ref) return snapshot;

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
				if (operation === "draft") target = await draftTarget(snapshot);
				const { definition } = await request(operation, target);
				if (definition.published) {
					cache.setQueryData<WorkflowDocument[]>(key, (items) =>
						items?.filter((item) => item.localId !== snapshot.localId));
				}
				store(acknowledge(latest.current, definition, snapshot.definition));
				await refresh();
			} catch (error) {
				const message = (error as Error).message;
				if (mounted.current) setFailure(message);
				if (/revision changed|already published/i.test(message)) {
					// A direct source save can propose a different ID. Resolve it
					// through the same host even if Back has closed this editor.
					let ref = target.definition.ref;
					if (!target.definition.document) {
						const imported = await request("parse", snapshot).catch(() => undefined);
						if (imported) ref = imported.definition.ref;
					}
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

	async function submit(operation: Operation, asCopy = false) {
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
			if (asCopy) return copy(next.definition);
			store({ ...next, yaml: operation === "parse" ? false : next.yaml });
			if (operation === "validate") setValidated({ result: data, catalogue });
		} catch (error) {
			if (ticket === generation.current && mounted.current) setFailure((error as Error).message);
		} finally {
			if (ticket === generation.current && mounted.current) setReading(undefined);
		}
	}

	return {
		session, readOnly, original, conflict, preview, failure, reading, submit,
		writing: write.isPending ? write.variables.operation : undefined,
		unsaved: dirty(session),
		endTyping: () => { typing.current = null; },
		select: (selection: string) => store({ ...latest.current, selection }),
		edit: (doc: Fields, target?: EditTarget) => {
			const merge = (!target || target.inPlace) && mergeTyping();
			change(editFields(latest.current, doc, merge, target?.selection, target?.presets));
		},
		update: (definition: Definition) => change(transact(latest.current, definition, mergeTyping())),
		history: (redo: boolean) => { invalidate(); store(travel(latest.current, redo)); },
		mode: (yaml: boolean) => {
			if (!yaml && !session.definition.document) return void submit("parse");
			if (reading === "parse") invalidate();
			store({ ...latest.current, yaml });
		},
		copy: () => session.definition.document ? copy(session.definition) : submit("parse", true),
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
