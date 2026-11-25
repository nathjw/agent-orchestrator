import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useBrowserView } from "./useRemoteBrowser";

class Socket {
	static OPEN = 1;
	static instances: Socket[] = [];
	readyState = 0;
	onopen?: () => void;
	onmessage?: (event: { data: string }) => void;
	onerror?: () => void;
	onclose?: () => void;
	send = vi.fn();
	close = vi.fn();
	constructor(public url: string) {
		Socket.instances.push(this);
	}
	open() {
		this.readyState = 1;
		this.onopen?.();
	}
	message(value: unknown) {
		this.onmessage?.({ data: JSON.stringify(value) });
	}
}
beforeEach(() => {
	Socket.instances = [];
	vi.stubGlobal("WebSocket", Socket);
});
afterEach(() => {
	cleanup();
	vi.unstubAllGlobals();
});
const options = {
	sessionId: "host-a/child",
	origin: { hostId: "host-a", sessionId: "child", proxyBase: "http://127.0.0.1:5010/fixture-token" },
	active: true,
	poppedOut: false,
	previewUrl: "http://localhost:4000/",
};

it("starts only for an explicitly visible remote browser", () => {
	const hook = renderHook((props) => useBrowserView(props), { initialProps: { ...options, active: false } });
	expect(Socket.instances).toHaveLength(0);
	hook.rerender(options);
	expect(Socket.instances[0].url).toBe("ws://127.0.0.1:5010/fixture-token/api/v1/sessions/child/remote-browser");
	act(() => Socket.instances[0].open());
	expect(Socket.instances[0].send).toHaveBeenCalledWith(JSON.stringify({ type: "navigate", url: options.previewUrl }));
	hook.unmount();
	expect(Socket.instances[0].close).toHaveBeenCalledOnce();
});

it("accepts pixel frames, rejects arbitrary image URLs and sends typed commands", () => {
	const hook = renderHook(() => useBrowserView(options));
	const ws = Socket.instances[0];
	act(() => {
		ws.open();
		ws.message({ type: "frame", data: "https://evil.example/track" });
	});
	expect(hook.result.current.remote.frame).toBeUndefined();
	act(() => ws.message({ type: "frame", data: "AA==" }));
	expect(hook.result.current.remote.frame).toBe("data:image/jpeg;base64,AA==");
	act(() => hook.result.current.remote.send({ type: "text", text: "explicit paste" }));
	expect(ws.send).toHaveBeenLastCalledWith(JSON.stringify({ type: "text", text: "explicit paste" }));
});

it("never carries a previous session's browsing target to another host", () => {
	const hook = renderHook((props) => useBrowserView(props), { initialProps: options });
	act(() => {
		Socket.instances[0].open();
		Socket.instances[0].message({ type: "state", url: "http://private-a.local/" });
	});
	hook.rerender({
		...options,
		sessionId: "host-b/child",
		origin: { ...options.origin, hostId: "host-b", proxyBase: "http://127.0.0.1:5011/other-token" },
		previewUrl: "",
	});
	expect(Socket.instances[0].close).toHaveBeenCalledOnce();
	act(() => Socket.instances[1].open());
	expect(Socket.instances[1].send).not.toHaveBeenCalled();
	expect(hook.result.current.navState.url).toBe("");
});
