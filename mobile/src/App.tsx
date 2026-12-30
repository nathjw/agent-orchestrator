import { Startup } from "./Startup";
import { useEffect, useState } from "react";
import { useWindow } from "./window";
import { request, type NativePort } from "./bridge";
import { HostScreen } from "./HostScreen";
import type { Snapshot } from "./hosts";

export function App({ port }: { port?: NativePort }) {
	const size = useWindow();
	const [attempt, setAttempt] = useState(0);
	const [failed, setFailed] = useState(false);
	const [initial, setInitial] = useState<{ snapshot: Snapshot; view?: string; coldLaunch?: boolean }>();
	useEffect(() => {
		const controller = new AbortController();
		const { signal } = controller;
		async function start() {
			await request(port, "bootstrap", signal);
			await request(port, "ready", signal);
			const { snapshot, view, coldLaunch } = await request(port, { op: "hosts" }, signal);
			if (!snapshot) throw new Error("Storage unavailable");
			if (!signal.aborted) setInitial({ snapshot, view, coldLaunch });
		}
		start().catch(() => { if (!signal.aborted) setFailed(true); });
		return () => controller.abort();
	}, [port, attempt]);

	if (initial && port) return <HostScreen port={port} initial={initial.snapshot} view={initial.view} coldLaunch={initial.coldLaunch} />;
	if (!failed) return <Startup stage="Starting…" />;
	return (
		<main className="startup" style={size.safe}>
			<section role="alert">
				<h1>Couldn’t start AO</h1>
				<p>Unlock this phone and check that Android System WebView is up to date.</p>
				<button onClick={() => { setFailed(false); setAttempt(attempt + 1); }}>Try again</button>
			</section>
		</main>
	);
}
