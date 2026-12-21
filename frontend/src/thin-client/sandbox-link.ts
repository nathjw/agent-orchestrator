import { get } from "node:http";
import type { ThinClientHosts } from "./hosts";

// Only the managed launcher passes this capability. No OS-wide URL handler
// accepts pairing instructions from websites or rendered messages.
export function sandboxLink(value: unknown): string | undefined {
	if (typeof value !== "string") return;
	const match = /^ao:\/\/sandbox\/([1-9]\d{0,4})\/[a-f0-9]{64}$/.exec(value);
	return match && Number(match[1]) <= 65535 ? value : undefined;
}

async function redeem(link: string) {
	if (!sandboxLink(link)) throw new Error("Invalid sandbox link.");
	const [, port, key] = new URL(link).pathname.split("/");
	const raw = await new Promise<string>((resolve, reject) => {
		// A direct request to a literal loopback address. No redirects, proxies
		// or renderer access to the short-lived handoff or the pairing code.
		const request = get({
			hostname: "127.0.0.1", port, path: "/sandbox", agent: false,
			headers: { Authorization: "Bearer " + key }, signal: AbortSignal.timeout(5000),
		}, response => {
			response.on("error", reject);
			if (response.statusCode !== 200 || !response.headers["content-length"] ||
				Number(response.headers["content-length"]) > 16384) {
				response.destroy();
				reject(new Error("Invalid handoff."));
				return;
			}
			let body = "";
			response.setEncoding("utf8");
			response.on("data", chunk => { body += chunk; });
			response.on("end", () => resolve(body));
		});
		request.on("error", reject);
	});
	const { sandbox, port: tunnel, code } = JSON.parse(raw);
	if (typeof sandbox !== "string" || !/^(?!-|\.{1,2}$)[\w.-]{1,255}$/.test(sandbox) ||
		!Number.isInteger(tunnel) || tunnel < 1 || tunnel > 65535 ||
		typeof code !== "string" || !/^[!-~]{0,8192}$/.test(code))
		throw new Error("Invalid sandbox connection.");
	return { label: sandbox, url: "http://127.0.0.1:" + tunnel, password: code };
}

export async function openSandboxLink(link: string, hosts: ThinClientHosts) {
	const input = await redeem(link).catch(() => undefined);
	if (!input) return { error: "The Agent Sandbox link expired. Open it again from the running harness." };
	try {
		return await hosts.openSandbox(input);
	} catch {
		return { error: "Cannot verify the sandbox host. Check its tunnel and try again." };
	}
}
