import type { Host } from "./hosts";
import type { Detail } from "./Shell";

export function Reference({ host, project, target, reason }: {
	host: Host; project: string; target?: Detail; reason?: string;
}) {
	const parts = target?.kind === "task" ? [
		target.sessionId, target.agent !== target.sessionId && target.agent, target.tab, target.journal,
		target.messageId, target.turnId, target.conversationId, target.runId, target.stepId, target.version,
		target.evidence, target.gateRevision, target.result?.id, target.result?.revision, target.pr?.url, target.pr?.number,
		target.pr && (target.pr.files ? "Files" : target.pr.checks ? "Checks" : "Reviews"),
		target.instance, target.agentInstance,
	] : target?.kind === "item" ? ["Queue", target.item, target.revision] : [];
	const text = [host.label, host.address, project || "General Chat", ...parts].filter(Boolean).join(" / ");
	return <section>
		{reason && <p role="status">{reason}</p>}
		<label>Reference · select to copy<textarea readOnly rows={3} value={text} onFocus={e => e.target.select()} /></label>
	</section>;
}
