import { Bot, ChevronsUpDown, ShieldCheck } from "lucide-react";
import { useRef, useState, type ReactNode } from "react";
import { Sheet } from "./Surface";

export function ApprovalField({ anchor, recipient, model, value, showRole, children }: {
	anchor: string; recipient: string; model?: string; value: string; showRole?: boolean;
	children: (close: () => void) => ReactNode;
}) {
	const [open, show] = useState(false);
	const trigger = useRef<HTMLButtonElement>(null);
	const close = () => show(false);
	return <div className="wide-choice approval-field" data-anchor={anchor}>
		<span>Approval policy</span>
		<button ref={trigger} type="button" aria-label={["Approval policy", recipient, value].join(" · ")}
			aria-haspopup="dialog" onClick={() => show(true)}>
			<ShieldCheck aria-hidden="true" />
			<span>{showRole && <small><bdi>{recipient}</bdi></small>}{value}</span>
			<ChevronsUpDown aria-hidden="true" />
		</button>
		{open && <Sheet small title="Approval policy" close={close} returnFocus={trigger.current ?? undefined}>
			<p className="policy-recipient"><Bot aria-hidden="true" />
				<span><bdi>{recipient}</bdi>{model && <> · <bdi>{model}</bdi></>}</span>
			</p>
			{children(close)}
		</Sheet>}
	</div>;
}
