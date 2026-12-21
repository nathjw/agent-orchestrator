// @vitest-environment node
import { createServer } from "node:http";
import { once } from "node:events";
import { expect, it, vi } from "vitest";
import { openSandboxLink, sandboxLink } from "./sandbox-link";
import type { ThinClientHosts } from "./hosts";

const key = "1".repeat(64);
it("accepts only launcher links to a fixed loopback handoff", () => {
	for (const part of ["0", "65536", "localhost", "1234?url=foo", "100/else"])
		expect(sandboxLink("ao://sandbox/" + part + "/" + key)).toBeUndefined();
	expect(sandboxLink("ao://sandbox/1234/key")).toBeUndefined();
	expect(sandboxLink("ao://sandbox/1234/" + key + "?code=secret")).toBeUndefined();
});

it("redeems a bounded handoff and returns only the selected host ID", async () => {
	const data = {sandbox:"demo",port:3011,code:"one-use"};
	const server = createServer((req, res) => {
		if (req.headers.authorization !== "Bearer " + key || req.url !== "/sandbox")
			return void res.writeHead(403).end();
		res.end(JSON.stringify(data));
	});
	server.listen(0, "127.0.0.1");
	await once(server,"listening");
	try {
		const link = "ao://sandbox/" + (server.address() as {port:number}).port + "/" + key;
		const openSandbox = vi.fn(async () => ({hostId:"target"}));
		const hosts = { openSandbox } as unknown as ThinClientHosts;
		expect(await openSandboxLink(link,hosts)).toEqual({hostId:"target"});
		expect(openSandbox).toHaveBeenCalledWith({label:"demo",url:"http://127.0.0.1:3011",password:data.code});
		data.port = -1;
		expect(await openSandboxLink(link,hosts)).toHaveProperty("error");
		expect(openSandbox).toHaveBeenCalledOnce();
	} finally {server.close();}
});
