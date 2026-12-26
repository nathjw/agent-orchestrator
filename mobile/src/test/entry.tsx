// Built only for the isolated fixture APK or browser verification.
import { createRoot } from "react-dom/client";
import { HostScreen } from "../HostScreen";
import { request } from "../bridge";
import { Fixture } from "./Fixture";
import "../style.css";

window.addEventListener("load", async () => {
	const port = window.aoBootstrap!;
	const signal = new AbortController().signal;
	await request(port, "bootstrap", signal);
	await request(port, "ready", signal);
	const { snapshot } = await request(port, { op: "hosts" }, signal);
	const host = snapshot?.hosts.find(item => item.handle === snapshot.active);
	if (!snapshot) throw new Error("Missing fixture registry");
	createRoot(document.getElementById("root")!).render(host
		? <Fixture host={host} port={port} initial={snapshot.workspace} />
		: <HostScreen initial={snapshot} port={port} />);
});
