import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import "./style.css";

document.addEventListener("DOMContentLoaded", () => {
	// WebView can expose link.sheet after a 404. Keep native recovery armed
	// until the bundled stylesheet has applied the shared theme.
	if (!getComputedStyle(document.documentElement).getPropertyValue("--background").trim()) return;

	const root = createRoot(document.getElementById("root")!);
	// Mount before load so the logo participates in WebView’s first visual frame.
	flushSync(() => root.render(<App port={window.aoBootstrap} />));
	window.addEventListener("pagehide", () => root.unmount(), { once: true });
}, { once: true });
