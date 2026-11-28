const CREDENTIAL_SCOPE_PREFIX = "@cred:";

/** The model-catalog scope a picker reads. Model catalogs are device-wide: only
 * a cloud credential scope (credentialModelScope) caches separately, and
 * anything else, including a project id, is the one catalog per agent. Keep in
 * sync with modelCatalogScope in backend/internal/service/agent/service.go. */
export function modelCatalogScope(scope: string): string {
	return scope.startsWith(CREDENTIAL_SCOPE_PREFIX) && scope.slice(CREDENTIAL_SCOPE_PREFIX.length).trim() !== "" ? scope : "";
}
