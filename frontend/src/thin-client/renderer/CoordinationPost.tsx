import type { ReactNode } from "react";
import { MessageRow } from "./MessageRow";
import type { MessagePresentation } from "./message-row";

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
	artifacts?: ReactNode;
}

export function CoordinationPost(props: CoordinationPostProps) {
	return <MessageRow id={props.id ?? `${props.sessionId ?? "unknown"}:${props.createdAt}`} text={props.text} originalText={props.originalText ?? props.text}
		reportProjectionMissing={props.reportProjectionMissing} presentation={props.presentation} carrierDelivery={props.carrierDelivery} pendingDelivery={props.pendingDelivery} reportState={props.state} superseded={props.superseded}
		senderIdentity={{ kind: "session", sessionId: props.sessionId, projectId: props.projectId, displayName: props.name }}
		queued={props.queued} progress={props.progress} createdAt={props.createdAt} notice={props.notice} actions={props.artifacts} diagnostic={props.diagnostic} envelope={props.envelope}>
		{props.children}
	</MessageRow>;
}
