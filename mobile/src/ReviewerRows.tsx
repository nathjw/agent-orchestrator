import { ChevronRight, CircleSlash, GitPullRequest, ShieldCheck } from "lucide-react";
import { reviewInstance } from "./conversation";
import { FileComposer } from "./Attachments";
import { useReviewCopies } from "./Workspace";
import { taskRoute } from "./discovery";
import type { Session } from "./client";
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

export function ReviewerRow({ lead, nav, member, findings = false, panel = false }: {
	lead: Session; nav: Navigation; member: Reviewer; findings?: boolean; panel?: boolean;
}) {
	const { role, run, round, unavailable } = member;
	const status = run?.status;
	const cancelled = status === "cancelled";
	const summary = findings && run?.body ? [panel || role === "Supporting" ? role : "", run.body] :
		[role && role + " reviewer", round && "Round " + round];
	const content = <>
		<span className="review-icon"><ShieldCheck /></span>
		<span className="member-copy"><strong>{member.name}</strong><small>{summary.filter(Boolean).join(" · ")}</small>
			{unavailable && !cancelled && <small>{unavailable}</small>}
			{member.readOnly === "Historical review" && <small>Check saved history</small>}</span>
		<ReviewStatus member={member} />
	</>;
	const copies = <ReviewCopies lead={lead} member={member} />;
	if (cancelled && findings) return <><details className="cancelled-review">
		<summary className="member-row"><CircleSlash /><span className="member-copy"><strong>Round {round}</strong>
			<small>Cancelled · {run?.githubReviewId ? "Published to provider" : "Publication unconfirmed"}</small>
		</span><ChevronRight /></summary>
		<small>{member.name} · {role} · {run?.targetSha}</small>{run?.body && <p>{run.body}</p>}
	</details>{copies}</>;
	if (unavailable) return <><div className="member-row" data-anchor={member.pin}>{content}</div>{copies}</>;
	return <button className="ghost member-row" data-anchor={member.pin}
		aria-description={reviewTarget(member) + (member.readOnly ? " · " + member.readOnly : "")}
		onClick={e => nav.open(taskRoute(lead, { tab: "Chat", reviewer: member.pin }), e.currentTarget)}>
		{content}<ChevronRight />
	</button>;
}
