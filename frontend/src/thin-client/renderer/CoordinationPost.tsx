import type { ReactNode } from "react";
import { MessageRow } from "./MessageRow";
import type { MessagePresentation } from "./message-row";
import { readCompletionPost } from "./coordination-post";

interface CoordinationPostProps {
	reportProjectionMissing?: boolean;
	id?: string;
	presentation?: MessagePresentation;
	carrierDelivery?: MessagePresentation["delivery"];
	pendingDelivery?: boolean;
	diagnostic?: string;
	envelope?: unknown;
	notice?: ReactNode;
	text: string;
	createdAt: string;
	sessionId?: string;
	projectId?: string;
	name?: string;
	state?: string;
	progress?: boolean;
	midTurn?: boolean;
	queued?: boolean;
	superseded?: boolean;
	originalText?: string;
	children?: ReactNode;
	/** Legacy report artifacts keep their existing session-confined path handling. */
	artifacts?: ReactNode;
}

/** Legacy adapter. Typed producer metadata always bypasses envelope classification. */
export function CoordinationPost(props: CoordinationPostProps) {
	const completion = !props.presentation && !props.state && !props.progress ? readCompletionPost(props.text.replace(/^(?::robot:|🤖)\s+/, "")) : undefined;
	return <MessageRow id={props.id ?? `${props.sessionId ?? "unknown"}:${props.createdAt}`} text={props.text} originalText={props.originalText ?? props.text}
		reportProjectionMissing={props.reportProjectionMissing} presentation={props.presentation} carrierDelivery={props.carrierDelivery} pendingDelivery={props.pendingDelivery} legacyState={props.state} superseded={props.superseded}
		legacyIdentity={{ kind: "session", sessionId: props.sessionId ?? completion?.sessionId, projectId: props.projectId, displayName: props.name }}
		queued={props.queued} progress={props.progress} createdAt={props.createdAt} notice={props.notice} actions={props.artifacts} diagnostic={props.diagnostic} envelope={props.envelope}>
		{props.children}
	</MessageRow>;
}
