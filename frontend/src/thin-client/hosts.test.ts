// @vitest-environment node
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { RemoteRegistry } from "../main/remote-registry";
import type { ActiveProxy } from "../main/remote-proxy";
import { IncompatibleRemoteVersionError } from "../main/remote-request";
import { readRemotes, setPasswordCipher } from "../main/remotes-store";
import { ThinClientHosts } from "./hosts";

let directory: string;
beforeEach(async () => {
	directory = await mkdtemp(join(tmpdir(), "ao-thin-hosts-"));
	setPasswordCipher(() => null);
});
afterEach(async () => {
	setPasswordCipher(() => null);
	await rm(directory, { recursive: true, force: true });
});

function setup() {
	const close = vi.fn(async () => undefined);
	const start = vi.fn(async () => ({ base: "http://127.0.0.1:1234/token", close }) as unknown as ActiveProxy);
	const registry = new RemoteRegistry(start);
	const identity = vi.fn(async () => "host-asb");
	const probe = vi.fn(async () => "online" as const);
	const pair = vi.fn(async () => ({
		kind: "paired" as const,
		token: "aod_device-secret",
	}));
	const service = new ThinClientHosts(join(directory, "remotes.json"), registry, {
		identity,
		probe,
		pair,
		deviceName: "Desktop",
	});
	return { service, identity, probe, pair, start, close };
}
const input = { label: "ASB", url: "http://127.0.0.1:3011", password: "pairing-code" };

describe("manual thin-client hosts", () => {
	it("pairs and connects without an account or a local daemon, keeping credentials out of views", async () => {
		const { service, pair, start } = setup();
		expect(await service.add(input)).toBe("online");
		expect(pair).toHaveBeenCalledWith(
			expect.objectContaining({ hostId: "host-asb" }),
			input.password,
			expect.objectContaining({ name: "Desktop" }),
		);
		expect(await service.list()).toEqual([{ hostId: "host-asb", label: "ASB", url: input.url }]);
		expect(await service.connect(input.url, "host-asb")).toMatchObject({
			hostId: "host-asb",
			base: "http://127.0.0.1:1234/token",
		});
		expect(start).toHaveBeenCalledWith(expect.objectContaining({ password: "aod_device-secret" }));
		expect(await readRemotes(join(directory, "remotes.json"))).toEqual([
			expect.objectContaining({ password: "aod_device-secret" }),
		]);
		expect(await readFile(join(directory, "remotes.json"), "utf8")).not.toContain(input.password);
	});

	it("refuses an identity change and closes an existing proxy", async () => {
		const { service, identity, close } = setup();
		await service.add(input);
		await service.connect(input.url);
		identity.mockResolvedValue("different-host");
		await expect(service.connect(input.url)).rejects.toThrow("identity changed");
		expect(close).toHaveBeenCalledOnce();
	});

	it("leaves the host unsaved when the device limit prevents pairing", async () => {
		const { service, pair, probe } = setup();
		pair.mockResolvedValueOnce({ kind: "device-limit" } as never);
		expect(await service.add(input)).toBe("device-limit");
		expect(probe).not.toHaveBeenCalled();
		expect(await service.list()).toEqual([]);
	});

	it("does not save an unauthorized credential or an incompatible host", async () => {
		const { service, pair, identity } = setup();
		pair.mockResolvedValueOnce({ kind: "unauthorized" } as never);
		expect(await service.add(input)).toBe("unauthorized");
		identity.mockRejectedValueOnce(new IncompatibleRemoteVersionError());
		expect(await service.add(input)).toBe("incompatible");
		expect(await service.list()).toEqual([]);
	});

	it("reuses an issued token when a health failure followed a spent pairing code", async () => {
		const { service, probe, pair } = setup();
		probe.mockResolvedValueOnce("offline" as never);
		expect(await service.add(input)).toBe("offline");
		expect(await service.add(input)).toBe("online");
		expect(pair).toHaveBeenCalledOnce();
	});

	it("does not trust a new host at an edited address", async () => {
		const { service, identity } = setup();
		await service.add(input);
		identity.mockResolvedValue("different-host");
		await expect(service.update(input.url, { url: "http://other:3011", password: "new-code" })).rejects.toThrow(
			"identity changed",
		);
		expect((await service.list())[0].url).toBe(input.url);
	});

	it("removing the saved connection closes only the client proxy", async () => {
		const { service, close, probe } = setup();
		await service.add(input);
		await service.connect(input.url);
		probe.mockClear();
		await service.remove(input.url);
		expect(await service.list()).toEqual([]);
		expect(close).toHaveBeenCalledOnce();
		expect(probe).not.toHaveBeenCalled();
	});
});

describe("Agent Sandbox handoff", () => {
	it("pairs once and reuses the saved device even after the code expires", async () => {
		const { service, pair } = setup();
		expect(await service.openSandbox(input)).toEqual({hostId: "host-asb"});
		expect(await service.openSandbox({...input, label: "Different", password: ""})).toEqual({hostId: "host-asb"});
		expect(pair).toHaveBeenCalledOnce();
		expect(await service.list()).toEqual([{hostId: "host-asb", url: input.url, label: "ASB"}]);
	});

	it("moves a paired identity without sending its token to a new address or losing a custom label", async () => {
		const {service, pair, probe, close} = setup();
		await service.add(input);
		await service.connect(input.url);
		probe.mockClear();
		pair.mockResolvedValueOnce({kind: "paired", token: "aod_new-device"});
		const url = "http://127.0.0.1:3012";
		expect(await service.openSandbox({...input, url, label: "Other"})).toEqual({hostId: "host-asb"});
		expect(probe).toHaveBeenCalledOnce();
		expect(probe).toHaveBeenCalledWith(expect.objectContaining({url,password:"aod_new-device"}));
		expect(await service.list()).toEqual([{hostId: "host-asb", url, label: "ASB"}]);
		expect(close).toHaveBeenCalledOnce();
	});

	it("refuses port reuse and identity changes without exposing credentials", async () => {
		const {service, identity, probe, pair} = setup();
		await service.add(input);
		probe.mockClear();
		pair.mockClear();
		identity.mockResolvedValueOnce("another-host");
		expect(await service.openSandbox(input)).toMatchObject({error: expect.stringContaining("Another saved host")});
		identity.mockResolvedValueOnce("host-asb").mockResolvedValueOnce("another-host");
		await expect(service.openSandbox(input)).rejects.toThrow("identity changed");
		expect(probe).not.toHaveBeenCalled();
		expect(pair).not.toHaveBeenCalled();
		expect(await service.list()).toEqual([{hostId:"host-asb",url:input.url,label:"ASB"}]);
	});
});
