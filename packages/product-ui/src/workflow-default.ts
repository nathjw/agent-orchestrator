export const implementationRef = "ao.implementation@1";
export const implementationLabel = "Implementation v1 (Default)";

export function effectiveWorkflow(value: { taskType?: string; workflowRef?: string }) {
	return value.workflowRef || ((!value.taskType || value.taskType === "implementation") ? implementationRef : "");
}

export function workflowLabel(value: Parameters<typeof effectiveWorkflow>[0]) {
	const ref = effectiveWorkflow(value);
	return ref === implementationRef ? implementationLabel : ref || "Default workflow";
}
