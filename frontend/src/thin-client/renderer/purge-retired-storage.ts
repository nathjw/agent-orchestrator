const retiredKeys = new Set(["ao.cloudPreparedSessions.v1", "ao.cloudShellTerminals"]);
const retiredPrefixes = [
	"ao.cloudNotifications.cleared:",
	"ao.cloud.files.",
	"cloud-chat-settings:",
	"cloud-chat-native:",
	"cloud-chat-approval:",
];

/** Delete retired Cloud state without reading its payload or touching remote-host preferences. */
export function purgeRetiredStorage(storage: Storage): void {
	// Removing backwards preserves indexes even when adjacent keys are retired.
	for (let index = storage.length - 1; index >= 0; index--) {
		const key = storage.key(index);
		if (key && ((key.startsWith("ao.agentModels.v1:") && !key.endsWith(':""')) || retiredKeys.has(key) || retiredPrefixes.some((prefix) => key.startsWith(prefix)))) {
			storage.removeItem(key);
		}
	}
}

// Imported before renderer stores so they cannot hydrate retired Cloud state.
for (const name of ["localStorage", "sessionStorage"] as const) {
	try {
		purgeRetiredStorage(window[name]);
	} catch {
		// Storage can be unavailable; retry on the next renderer start.
	}
}
