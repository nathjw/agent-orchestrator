import { CircleAlert, type LucideIcon } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { BusyIcon } from "./BusyIcon";

// Only pane owners opt into centring. Embedded checks share the quiet inline
// treatment, and quick reads never mount or announce a loading placeholder.
export function ReadState({ label, pane, icon: Icon }: { label: string; pane?: boolean; icon?: LucideIcon }) {
	const [visible, show] = useState(false);
	useEffect(() => {
		if (Icon) return;
		const timer = setTimeout(() => show(true), 200);
		return () => clearTimeout(timer);
	}, [Icon]);
	if (!visible && !Icon) return null;
	return <div role="status" className={pane ? "read-state pane-state" : "read-state"}>
		<span>{Icon ? <Icon aria-hidden /> : <BusyIcon />}</span>{label}
	</div>;
}

export function RequestNotice({ title = "Request unconfirmed", children, check, disabled }: {
	title?: string; children: ReactNode; check: () => void; disabled: boolean;
}) {
	return <div className="request-notice">
		<CircleAlert aria-hidden />
		<div role="status"><strong>{title}</strong><small>{children}</small></div>
		<button className="ghost" disabled={disabled} onClick={check}>Check status</button>
	</div>;
}
