import type { ReactNode } from "react";

/** Keep the model choices together and let approval wrap as a unit. */
export function ProjectAgentRow({ label, children, approval, memories }: {
	label: string;
	children: ReactNode;
	approval: ReactNode;
	memories?: ReactNode;
}) {
	return (
		<div role="group" aria-label={label} className="settings-content-row flex flex-wrap items-center justify-end gap-x-5 gap-y-2">
			<span className="mr-auto text-sm font-medium @max-[36rem]:basis-full">{label}</span>
			<div className="flex min-w-0 flex-wrap items-center gap-2 @max-[36rem]:mr-auto">{children}</div>
			<div className="flex min-w-0 items-center gap-2 text-control text-settings-muted">
				Approval
				{approval}
			</div>
			{memories && <div className="flex basis-full justify-end empty:hidden @max-[36rem]:justify-start">{memories}</div>}
		</div>
	);
}
