const retiredKeys = new Set([
	"ao.cloudPreparedSessions.v1", "ao.cloudShellTerminals",
	"ao.taskComposer.preferences.v1",
	"ao.chat.modelFavorites", "ao.clone.lastDestinationParent", "ao.import.lastRemoteUrl",
]);
const retiredPrefixes = [
	"ao.agentModels.v1:",
	"ao.cloudNotifications.cleared:",
	"ao.cloud.files.",
	"cloud-chat-settings:",
	"cloud-chat-native:",
	"cloud-chat-approval:",
];

function isRetiredDraft(storage: Storage, key: string): boolean {
	if (!key.startsWith("ao.chat.draft:")) return false;
	try {
		const value: unknown = JSON.parse(storage.getItem(key) ?? "null");
		return value !== null && typeof value === "object" && "schemaVersion" in value &&
			(value.schemaVersion === 1 || value.schemaVersion === 2);
	} catch {
		return false;
	}
}

/** Delete retired desktop, Cloud and draft state; preserve current host preferences and scope leases. */
export function purgeRetiredStorage(storage: Storage): void {
	// Removing backwards preserves indexes even when adjacent keys are retired.
	for (let index = storage.length - 1; index >= 0; index--) {
		const key = storage.key(index);
		if (key && (retiredKeys.has(key) || retiredPrefixes.some((prefix) => key.startsWith(prefix)) || isRetiredDraft(storage, key))) {
			storage.removeItem(key);
		}
	}
}

// Imported before renderer stores so they cannot hydrate retired desktop and Cloud state.
for (const name of ["localStorage", "sessionStorage"] as const) {
	try {
		purgeRetiredStorage(window[name]);
	} catch {
		// Storage can be unavailable; retry on the next renderer start.
	}
}
