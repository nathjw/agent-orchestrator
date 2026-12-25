import { skipToken, useIsMutating, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useLayoutEffect, useRef, useState } from "react";
import { diagnostic, technical, type Diagnostic } from "../lib/workflow-diagnostics";
import { apiErrorException } from "../lib/api-error-exception";
import { clientForSessionHost } from "../lib/host-clients";
import type { Template, TemplateDraft, TemplateRequest, TemplateResponse } from "../lib/agent-templates";
import { projection } from "../lib/workflow-session";
import type { Catalogue } from "../lib/workflow-definitions";

export type TemplateScope = { hostId: string; projectId: string; connection?: number; catalogue: Catalogue };

export async function requestTemplate({ hostId, projectId }: TemplateScope, body: TemplateRequest) {
	const { data, error } = await clientForSessionHost(hostId).POST("/api/v1/projects/{projectId}/workflows/templates", {
		params: { path: { projectId } }, body,
	});
	if (!data || error) throw apiErrorException(error, "Template request failed. Check the host connection.");
	return data;
}

// The same bounded host importer handles incomplete template YAML. It does
// not require a valid contract. Only preview and publish compile templates.
export async function parseTemplateSource({ hostId, projectId }: TemplateScope, ref: string, source: string) {
	const { data, error } = await clientForSessionHost(hostId).POST("/api/v1/projects/{projectId}/workflows", {
		params: { path: { projectId } },
		body: { operation: "parse", definition: { ref, revision: 0, published: false, source } },
	});
	const doc = projection(data?.definition.document);
	if (!doc || error) throw apiErrorException(error, "Check the template YAML.");
	return doc;
}

type Action = "archive" | "restore" | "discard" | "draft" | "publish";
type Write = { operation: Action; target: Template; draft?: TemplateDraft };

export function useAgentTemplates(scope: TemplateScope) {
	const cache = useQueryClient();
	const { hostId, projectId, connection } = scope;
	const mutationKey = ["agent-templates", hostId, projectId];
	const catalogueKey = ["workflow-catalogue", hostId, projectId];
	const localKey = ["local-templates", hostId, projectId];
	const { data: local = [] } = useQuery<TemplateDraft[]>({ queryKey: localKey, queryFn: skipToken, gcTime: Infinity });
	const query = useQuery({
		queryKey: [...catalogueKey, connection, "template-list"], retry: false, refetchOnMount: "always",
		queryFn: async () => {
			const result = await requestTemplate(scope, { operation: "list", includeArchived: true });
			if (!result.templates) throw new Error("Template list unavailable.");
			return result.templates;
		},
	});
	const templates = (query.data ?? []).map(t => ({
		...t, source: scope.catalogue.templates?.find(p => p.ref === t.ref)?.source,
	}));
	function hasLocal(id: string) {
		return cache.getQueryData<TemplateDraft[]>(localKey)?.some(d => d.key === id);
	}
	function remember(next: TemplateDraft) {
		cache.setQueryData<TemplateDraft[]>(localKey, (all = []) => [next, ...all.filter(d => d.key !== next.key)]);
	}
	function forget(draft: TemplateDraft) {
		cache.setQueryData<TemplateDraft[]>(localKey, (all = []) => all.filter(d => d.key !== draft.key));
	}
	const busy = useIsMutating({ mutationKey }) > 0;
	const write = useMutation({
		mutationKey, retry: false, networkMode: "always",
		mutationFn: async ({ operation, target, draft }: Write) => {
			const { ref, revision, generation } = target;
			const { template } = await requestTemplate(scope, { operation, ref, revision, generation, source: draft?.source });
			if (operation !== "discard" && (!template || template.ref !== ref ||
				(draft && (template.published !== (operation === "publish") || !Number.isSafeInteger(template.revision) ||
					template.revision <= revision)) ||
				(!draft && template.archived !== (operation === "archive"))))
				throw new Error("Unexpected template response. Check the host before continuing.");
			// A save advances the buffer's base even if its contents have changed.
			// Publication and discard can retire only the exact submitted snapshot.
			const current = draft && cache.getQueryData<TemplateDraft[]>(localKey)?.find(d =>
				d.key === draft.key && d.ref === ref && d.saved?.revision === draft.saved?.revision);
			if (current && draft) {
				if (operation === "draft") remember({ ...current, saved: template });
				else if ((operation === "discard" || operation === "publish") && current.source === draft.source &&
					JSON.stringify(current.rows) === JSON.stringify(draft.rows)) forget(current);
			}
			return template;
		},
		onSettled: () => cache.invalidateQueries({ queryKey: catalogueKey }),
	});
	// Keep the originating editor mounted through catalogue refresh so it can
	// offer the link prompt even after the submitted buffer has been retired.
	const submitting = write.isPending ? write.variables.draft : undefined;
	return { query, templates, local, hasLocal, remember, forget, busy, submitting, write: write.mutateAsync };
}
export type TemplateStore = ReturnType<typeof useAgentTemplates>;

export function useTemplateRead() {
	const generation = useRef(0);
	const [pending, setPending] = useState("");
	const [error, setError] = useState("");
	const [issue, setIssue] = useState<Diagnostic>();
	useLayoutEffect(() => () => { generation.current++; }, []);
	function reset() {
		generation.current++;
		setPending("");
		setError("");
		setIssue(undefined);
	}
	async function run<T>(label: string, task: () => Promise<T>, success: (data: T) => void) {
		const token = ++generation.current;
		setPending(label);
		setError("");
		setIssue(undefined);
		try {
			const result = await task();
			if (token === generation.current) success(result);
		} catch (e) {
			if (token === generation.current) {
				setError(technical((e as Error).message));
				setIssue(diagnostic(e));
			}
		} finally {
			if (token === generation.current) setPending("");
		}
	}
	return { pending, error, issue, reset, run, setError };
}

export function useTemplateUses(scope: TemplateScope, ref?: string) {
	return useQuery<TemplateResponse>({
		// Workflow saves and workflowsChanged invalidate this project prefix.
		queryKey: ["workflow-catalogue", scope.hostId, scope.projectId, scope.connection, "template-uses", ref],
		enabled: !!ref, retry: false, refetchOnMount: "always",
		queryFn: () => requestTemplate(scope, { operation: "uses", ref }),
	});
}
