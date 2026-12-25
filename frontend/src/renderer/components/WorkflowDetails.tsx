import type { Definition } from "../lib/workflow-definitions";
import { Input } from "./ui/input";

export type Details = NonNullable<Definition["initialDetails"]>;

export function WorkflowDetails({ value, change, disabled }: {
	value: Details;
	change: (value: Details) => void;
	disabled?: boolean;
}) {
	return (
		<fieldset disabled={disabled} className="grid min-w-0 gap-3">
			<label className="grid min-w-0 gap-1">Name
				<Input required maxLength={90} value={value.name} aria-invalid={!value.name.trim()}
					onChange={e => change({ ...value, name: e.target.value })} />
				{!value.name.trim() && <span className="text-xs text-error">Enter a name.</span>}
			</label>
			<label className="grid min-w-0 gap-1">Description
				<textarea rows={3} maxLength={300} value={value.description}
					className="w-full resize-y rounded-md border border-border bg-background p-2"
					onChange={e => change({ ...value, description: e.target.value })} />
			</label>
			<p className="text-xs text-muted-foreground">These details apply across versions. The ID stays the same.</p>
		</fieldset>
	);
}
