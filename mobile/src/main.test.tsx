import { act } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";

afterEach(() => {
	act(() => { window.dispatchEvent(new Event("pagehide")); });
	delete window.aoBootstrap;
	document.documentElement.style.removeProperty("--background");
	document.head.replaceChildren();
	document.body.replaceChildren();
	vi.resetModules();
});

it.each([false, true])("requires the bundled stylesheet before bootstrap (loaded=%s)", async loaded => {
	document.body.innerHTML = '<div id="root"></div>';
	const link = document.createElement("link");
	link.rel = "stylesheet";
	link.href = "/assets/index-test.css";
	document.head.append(link);
	// Android WebView can expose a sheet object even when the request was a 404.
	Object.defineProperty(link, "sheet", { value: new CSSStyleSheet() });
	if (loaded) document.documentElement.style.setProperty("--background", "#151618");
	const postMessage = vi.fn();
	window.aoBootstrap = { postMessage, onmessage: null };
	await act(async () => {
		await import("./main");
		document.dispatchEvent(new Event("DOMContentLoaded"));
		expect(document.querySelectorAll('[role="status"] img')).toHaveLength(loaded ? 1 : 0);
	});
	expect(postMessage).toHaveBeenCalledTimes(loaded ? 1 : 0);
	act(() => { window.dispatchEvent(new Event("load")); });
	expect(postMessage).toHaveBeenCalledTimes(loaded ? 1 : 0);
});
