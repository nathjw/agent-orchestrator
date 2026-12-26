export interface NativePort {
	postMessage(data: string): void;
	onmessage: ((event: MessageEvent<string>) => void) | null;
}

declare global {
	interface Window { aoBootstrap?: NativePort }
}

type Operation = "bootstrap" | "ready";
let sequence = 0;

// Startup is sequential. Own the single reply listener until completion or abort.
export function request(port: NativePort | undefined, op: Operation, signal: AbortSignal): Promise<void> {
	return new Promise((resolve, reject) => {
		if (!port || port.onmessage || signal.aborted) return reject(new Error("Bridge unavailable"));
		const id = String(++sequence);
		function finish(success: boolean) {
			clearTimeout(timeout);
			signal.removeEventListener("abort", cancel);
			port!.onmessage = null;
			if (success) resolve();
			else reject(new Error("Startup failed"));
		}
		function cancel() {
			finish(false);
			try { port!.postMessage(JSON.stringify({ v: 1, id, op: "cancel" })); } catch { /* detached */ }
		}
		const timeout = setTimeout(cancel, 5000);
		signal.addEventListener("abort", cancel);
		port.onmessage = ({ data }) => {
			if (typeof data !== "string" || data.length > 512) return finish(false);
			try {
				const reply = JSON.parse(data);
				if (reply.id !== id) return;
				finish(reply.v === 1 && reply.result === (op === "bootstrap" ? "unpaired" : "ready"));
			} catch {
				finish(false);
			}
		};
		try {
			port.postMessage(JSON.stringify({ v: 1, id, op }));
		} catch {
			finish(false);
		}
	});
}
