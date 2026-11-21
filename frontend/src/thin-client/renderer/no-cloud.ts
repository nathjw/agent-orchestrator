import type { CloudCpClient } from "../../renderer/lib/cloud-cp";
import type { UseCloudCpResult } from "../../renderer/hooks/useCloudCp";

const disabled = async (): Promise<never> => {
	throw new Error("AO Cloud is unavailable in AO Remote.");
};
const client = new Proxy({} as CloudCpClient, { get: () => disabled });
export const cloudCpFetch = disabled;
export const createRendererCloudCpClient = (..._args: unknown[]) => client;
export function useCloudCp(_enabled = true): UseCloudCpResult {
	return { client, ready: false, baseUrl: "", userId: "" };
}
