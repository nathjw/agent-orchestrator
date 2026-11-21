import type { UseCloudSessionResult } from "../../renderer/lib/cloud-session";
export type { CloudAccount } from "../../shared/cloud-account";
export function isCloudSignInConfigured(..._args: unknown[]) {
	return false;
}
export function useCloudSession(): UseCloudSessionResult {
	return {
		configured: false,
		session: null,
		status: "unauthenticated",
		signIn: () => undefined,
		signOut: async () => undefined,
	};
}
