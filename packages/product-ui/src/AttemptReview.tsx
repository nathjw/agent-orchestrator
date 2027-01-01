import { grantForRun, type DraftRun } from "./schedule-drafts";
import { differences, priorEffects } from "./automation-control";

type Settings = Parameters<typeof differences>[0] & { revision: number };
type Evidence = {
	run: Parameters<typeof priorEffects>[0] & DraftRun;
	turn?: Parameters<typeof priorEffects>[1] & { effectiveApprovalMode?: string; turnId?: string };
	settings?: Settings;
};

export function AttemptReview({ previous, original, current }: { previous: Evidence; original: Evidence; current: Settings }) {
	if (!original.settings) return <p role="alert">Original settings unavailable.</p>;
	const draftGrant = grantForRun(original.settings.draftGrant, original.run);
	const changes = differences({ ...original.settings, draftGrant }, current, original.turn?.effectiveApprovalMode);
	return <>
		<strong>Original trigger · v{original.settings.revision}</strong>
		<p>{original.run.id} · {original.run.scheduledFor}</p>
		<strong>Changes since the original attempt · v{current.revision}</strong>
		{changes.length ? changes.map(line => <p key={line} style={{ whiteSpace: "pre-wrap" }}>{line}</p>) : <p>No saved settings changed.</p>}
		<strong>Previous effects</strong>
		<p>{priorEffects(previous.run, previous.turn)}</p>
		{previous.turn?.artifacts.map(file => <p key={file.path}>{file.path}</p>)}
	</>;
}
