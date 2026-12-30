import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import "./style.css";

window.addEventListener("load", () => {
	// WebView can expose link.sheet after a 404. Keep native recovery armed
	// until the bundled stylesheet has applied the shared theme.
	if (!getComputedStyle(document.documentElement).getPropertyValue("--background").trim()) return;

	const root = createRoot(document.getElementById("root")!);
	// The native first-frame callback follows this local load event.
	flushSync(() => root.render(<App port={window.aoBootstrap} />));
	window.addEventListener("pagehide", () => root.unmount(), { once: true });
}, { once: true });
