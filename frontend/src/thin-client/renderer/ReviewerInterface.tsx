import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../../renderer/components/ui/select";

export type ReviewerInterface = "" | "chat" | "tui";

/** Selects the next review pass, without changing a running review. */
export function ReviewerInterfaceChoice({ value, onChange, disabled }: {
	value: ReviewerInterface; onChange: (value: ReviewerInterface) => void; disabled: boolean;
}) {
	return <div className="flex min-h-8 items-center justify-between gap-3 py-1 text-sm">
		<span>Review interface</span>
		<Select value={value || "saved"} onValueChange={(next) => onChange(next === "saved" ? "" : next as ReviewerInterface)} disabled={disabled}>
			<SelectTrigger aria-label="Review interface" className="h-control-md max-w-[11rem] text-xs" size="sm"><SelectValue /></SelectTrigger>
			<SelectContent align="end">
				<SelectItem value="saved">Saved / automatic</SelectItem>
				<SelectItem value="chat">Chat</SelectItem>
				<SelectItem value="tui">Terminal UI</SelectItem>
			</SelectContent>
		</Select>
	</div>;
}
