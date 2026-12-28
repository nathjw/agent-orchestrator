import { supportsLaunch } from "../../../../packages/product-ui/src/workflow-inputs";
import { STANDALONE_WORKSPACE_ID } from "../types/workspace";
import { useMemo } from "react";
import { useShellMaybe } from "../lib/shell-context";
import { useQuery } from "@tanstack/react-query";
import { clientForSessionHost } from "../lib/host-clients";
import type { components } from "../../api/schema";

export type TaskType = NonNullable<components["schemas"]["SpawnSessionRequest"]["taskType"]>;
export type WorkflowDraft = Pick<
	components["schemas"]["SpawnSessionRequest"],
	"taskType" | "workflowRef" | "workflowPublisher" | "workflowPanelKey" | "requestedOutput" | "review"
>;
export const taskTypeLabels: Record<TaskType, string> = {
	get implementation() {
		return "Implementation";
	},
	get planning() {
		return "Planning";
	},
	get pr_review() {
		return "PR Review";
	},
};
// The library and mounted launch forms share one request per connection.
// A newly paired host must not inherit the previous connection's preview.
export function useWorkflowConnection(hostId?: string) {
	return useShellMaybe()?.remoteHosts?.find(host => host.hostId === hostId)?.revision;
}

export function useCatalogue(hostId?: string, projectId?: string, enabled = true, connection?: number) {
	const current = useWorkflowConnection(hostId);
	connection ??= current;
	return useQuery({
		queryKey: connection === undefined
			? ["workflow-catalogue", hostId, projectId]
			: ["workflow-catalogue", hostId, projectId, connection],
		enabled: enabled && !!projectId,
		retry: false,
		queryFn: async () => {
			const { data, error } = await clientForSessionHost(hostId).GET("/api/v1/projects/{projectId}/workflows", {
				params: { path: { projectId: projectId! }, query: projectId === STANDALONE_WORKSPACE_ID ? { launchOnly: true } : { includeArchived: true } },
			});
			if (error || !data?.definitions) {
				throw new Error("Could not load workflows. Check that this host supports the project catalogue and you have access.");
			}
			// Archived sources are still needed for exact calls, port checks and saved choices.
			if (!data.archived?.length) return data;
			return {
				...data, definitions: [...data.definitions, ...data.archived],
				calls: { ...data.calls, ...data.archivedCalls },
			};
		},
	});
}
export function useTaskTypes(hostId?: string, enabled = true, projectId?: string) {
	const catalogue = useCatalogue(hostId, projectId, enabled);
	const connection = useWorkflowConnection(hostId);
	const types = useQuery({
		queryKey: connection === undefined ? ["task-types", hostId] : ["task-types", hostId, connection],
		enabled,
		retry: false,
		queryFn: async () => {
			const { data, error } = await clientForSessionHost(hostId).GET("/api/v1/task-types");
			if (error || !data?.types) throw new Error("Could not load task types.");
			return data.types;
		},
	});
	// Validation and replay need every compatible pin, including archived ones.
	const definitions = catalogue.data?.definitions;
	const options = useMemo(() => definitions && types.data?.map(t => ({
		...t,
		archivedRefs: definitions.filter(d => d.published && d.family?.archived && d.taskType === t.type).map(d => d.ref),
		workflowRefs: definitions.filter(d => d.published && !d.family?.archived && d.taskType === t.type).map(d => d.ref),
	})), [definitions, types.data]);
	// Older hosts could preview readers but silently ignored their key on delegation.
	const canDelegateWorkflow = !catalogue.isError && supportsLaunch(catalogue.data) && catalogue.data?.delegateReaderKeys === true;
	return options ? { ...types, data: options, canDelegateWorkflow } : { ...types, canDelegateWorkflow };
}
export function workflowSupported(value: WorkflowDraft, types?: (components["schemas"]["DomainTaskTypeOption"] & { archivedRefs?: string[] })[]) {
	return (
		!value.workflowRef ||
		Boolean(
			types?.some(
				(option) =>
					option.type === (value.taskType ?? "implementation") &&
					(option.workflowRefs?.includes(value.workflowRef!) || option.archivedRefs?.includes(value.workflowRef!)),
			),
		)
	);
}
export type WorkflowLaunchFields = WorkflowDraft & Pick<components["schemas"]["SpawnSessionRequest"], "workflowReaderKey">;
export function workflowFields(value: WorkflowLaunchFields): WorkflowLaunchFields {
	const pin = value.workflowRef ? { workflowRef: value.workflowRef, workflowReaderKey: value.workflowReaderKey } : {};
	const taskType = value.taskType ?? "implementation";
	if (taskType === "implementation") return value.workflowRef
		? { ...pin, ...(value.workflowPublisher && { workflowPublisher: value.workflowPublisher }), ...(value.workflowPanelKey && { workflowPanelKey: value.workflowPanelKey }) }
		: {};
	if (taskType === "planning")
		return {
			taskType,
			...pin,
			...(value.requestedOutput ? { requestedOutput: value.requestedOutput } : {}),
		};
	return { taskType, review: value.review };
}
export function workflowValid(value: WorkflowDraft) {
	return value.taskType !== "pr_review" || Boolean(value.review?.pr.trim());
}
export function changeWorkflow(taskType: TaskType): WorkflowDraft {
	return {
		taskType,
		workflowRef: undefined,
		workflowPublisher: undefined,
		workflowPanelKey: undefined,
		requestedOutput: undefined,
		review: taskType === "pr_review" ? { pr: "", publish: true, autoArchiveOnMerge: true } : undefined,
	};
}
