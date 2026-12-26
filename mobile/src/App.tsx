import { UnpairedHostView, type UnpairedHostModel } from "@aoagents/product-ui/UnpairedHostView";
import { useEffect, useState } from "react";
import logo from "../../frontend/assets/ao-logo.svg";
import { request, type NativePort } from "./bridge";

const unpaired: UnpairedHostModel = {
	title: "Pair a host",
	description: "Use a host address reachable from this phone and a new one-time pairing code. This phone pairs independently of Desktop.",
};

export function App({ port }: { port?: NativePort }) {
	const [state, setState] = useState<"loading" | "mounted" | "unpaired" | "failed">("loading");
	useEffect(() => {
		if (state === "failed" || state === "unpaired") return;
		const controller = new AbortController();
		const { signal } = controller;
		// Acknowledge only after React commits the unpaired view.
		request(port, state === "loading" ? "bootstrap" : "ready", signal).then(
			() => { if (!signal.aborted) setState(state === "loading" ? "mounted" : "unpaired"); },
			() => { if (!signal.aborted) setState("failed"); },
		);
		return () => controller.abort();
	}, [port, state]);

	return (
		<main>
			<header><img src={logo} alt="" width="48" height="48" />Agent Orchestrator</header>
			{state === "loading" && <p role="status">Starting…</p>}
			{state === "failed" && (
				<section role="alert">
					<h1>Couldn’t start AO</h1>
					<p>Check that Android System WebView is up to date, then try again.</p>
					<button onClick={() => setState("loading")}>Try again</button>
				</section>
			)}
			{(state === "mounted" || state === "unpaired") && (
				<section>
					<UnpairedHostView model={unpaired}>
						<fieldset disabled aria-describedby="availability">
							<label>Host name<input autoComplete="off" /></label>
							<label>Address<input type="url" autoComplete="off" /></label>
							<label>Pairing code<input type="password" autoComplete="off" /></label>
							<button type="button">Pair host</button>
						</fieldset>
						<p role="status" id="availability">
							{state === "mounted" ? "Starting…" : "No host paired. Pairing is unavailable in this build."}
						</p>
					</UnpairedHostView>
				</section>
			)}
		</main>
	);
}
