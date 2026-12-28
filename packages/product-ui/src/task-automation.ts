export function implementationTask(type?: string) {
	return !type || type === "implementation";
}

export const mergeLabels = {
	off: "Off", pending: "Waiting", blocked: "Blocked", merged: "Merged",
} as const;
