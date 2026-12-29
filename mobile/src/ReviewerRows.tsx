import { ChevronRight, CircleSlash, GitPullRequest, ShieldCheck } from "lucide-react";
import { reviewInstance } from "./conversation";
import { FileComposer } from "./Attachments";
import { useReviewCopies, useView } from "./Workspace";
import { instance, taskRoute } from "./discovery";
import type { PairedClient, Session } from "./client";
import { EvidenceText } from "./EvidenceText";
import { reviewContext, reviewTarget, type Reviewer } from "./reviewers";
import type { Navigation } from "./Shell";
import "./reviewers.css";

export function ReviewCopies({ lead, member, excludeVersion }: { lead: Session; member: Reviewer; excludeVersion?: string }) {
	const project = lead.projectId ?? "";
	const owner = member.reviewId;
	const instance = reviewInstance(lead, member);
	const { handle, versions } = useReviewCopies(project, instance, owner);
	return <>{versions.filter(version => version !== excludeVersion).map(version => <FileComposer key={version} handle={handle} closed disabled
		scope={{ project, instance, owner, version, kind: "review", draft: "reply" }} />)}</>;
}

export function ReviewerLine({ member }: { member: Reviewer }) {
	return <div className="review-line"><GitPullRequest /><span>{reviewContext(member) || "Reviewer"}</span>
		<ReviewStatus member={member} /></div>;
}

function ReviewStatus({ member }: { member: Reviewer }) {
	return <small className={"review-status " + (member.status === "Approved" ? "approved" :
		member.status === "Changes requested" ? "requested" : "")}>{member.status}</small>;
}

export function ReviewDisclosure({ lead, pin, className, children }: {
	lead: Session; pin: string; className: "cancelled-review" | "publication"; children: React.ReactNode;
}) {
	const [open, setOpen] = useView({ project: lead.projectId ?? "", instance: instance(lead), form: "Reviews", version: pin },
		className, false);
	return <details className={className} open={open} onToggle={e => setOpen(e.currentTarget.open || undefined)}>
		{children}
	</details>;
}

export function ReviewerRow({ lead, nav, member, findings = false, client }: {
	lead: Session; nav: Navigation; member: Reviewer; findings?: boolean; client?: PairedClient;
}) {
	const { role, run, round, unavailable } = member;
	const cancelled = run?.status === "cancelled";
	const summary = findings ? [role] :
		[role && role + " reviewer", round && "Round " + round];
	const content = <>
		<span className="review-icon"><ShieldCheck /></span>
		<span className="member-copy"><strong>{member.name}</strong><small>{summary.filter(Boolean).join(" · ")}</small>
			{unavailable && !cancelled && <small>{unavailable}</small>}
			{member.readOnly === "Historical review" && <small>Check saved history</small>}</span>
		<ReviewStatus member={member} />
	</>;
	const copies = <ReviewCopies lead={lead} member={member} />;
	const body = findings && run?.body && <EvidenceText lead={lead} client={client} pin={member.pin}
		kind="review" text={run.body} description={reviewTarget(member)} />;
	if (cancelled && findings) return <><ReviewDisclosure className="cancelled-review" lead={lead} pin={member.pin}>
		<summary className="member-row" data-anchor={member.pin}><CircleSlash /><span className="member-copy"><strong>Round {round}</strong>
			<small>Cancelled · {run?.githubReviewId ? "Published to provider" : "Publication unconfirmed"}</small>
		</span><ChevronRight /></summary>
		<small>{member.name} · {role} · {run?.targetSha}</small>{body}
	</ReviewDisclosure>{copies}</>;
	const header = unavailable ? <div className="member-row" data-anchor={member.pin}>{content}</div> :
		<button className="ghost member-row" data-anchor={member.pin} data-destination={member.pin}
			aria-description={reviewTarget(member) + (member.readOnly ? " · " + member.readOnly : "")}
			onClick={e => nav.open(taskRoute(lead, { tab: "Chat", reviewer: member.pin }), e.currentTarget)}>
			{content}<ChevronRight />
		</button>;
	if (!findings) return <>{header}{unavailable && copies}</>;
	return <div className="review-finding">{header}{body}{unavailable && copies}</div>;
}
