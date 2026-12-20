import { Check } from "@/components/app-icons";
import type { ReactNode } from "react";
import { cn } from "../../lib/utils";
import { OptionMenu, OptionMenuContent, OptionMenuItem, OptionMenuTrigger } from "../ui/option-menu";

export type EffortChoice = { value: string; label?: string };
export type EffortAvailability = "supported" | "unsupported" | "unknown" | "launch-unavailable";
export type EffortMenuProps = {
	value: string;
	choices: EffortChoice[];
	onChange: (value: string) => void;
	defaultValue?: string | null;
	defaultEffort?: string;
	availability?: EffortAvailability;
	/** Chat composer menus: 12px rows with muted inactive items, like the model list. */
	compact?: boolean;
};

const EFFORT_LABELS = {
	none: "None",
	minimal: "Minimal",
	low: "Low",
	medium: "Medium",
	high: "High",
	xhigh: "Extra high",
	max: "Max",
} as const;

function effortLevelLabel(value: string): (typeof EFFORT_LABELS)[keyof typeof EFFORT_LABELS] | undefined {
	return Object.hasOwn(EFFORT_LABELS, value) ? EFFORT_LABELS[value as keyof typeof EFFORT_LABELS] : undefined;
}

export function formatEffortLabel(value: string): string {
	const label = effortLevelLabel(value.trim().toLowerCase());
	return label ?? (value.charAt(0).toUpperCase() + value.slice(1));
}

type EffortDisplayLabelInput = {
	value: string;
	choices: EffortChoice[];
	followLabel: string;
	defaultEffort?: string;
};

export function effortDisplayLabel({ value, choices, followLabel, defaultEffort }: EffortDisplayLabelInput): string {
	if (value) return choices.find((choice) => choice.value === value)?.label || formatEffortLabel(value);
	const reported = defaultEffort?.trim().toLowerCase();
	if (!reported) return followLabel;
	const choice = choices.find(
		(item) => item.value.toLowerCase() !== "default" && (item.value.toLowerCase() === reported || item.label?.toLowerCase() === reported),
	);
	if (choice) return choice.label || formatEffortLabel(choice.value);
	// A provider's default description may be prose, so only a known level name
	// is trusted as a label.
	return effortLevelLabel(reported) ?? followLabel;
}

export function EffortMenuItems({ value, choices, onChange, defaultValue = "", defaultEffort, availability = "supported", compact = false }: EffortMenuProps) {
	const rowSize = compact ? "text-xs" : "text-[length:var(--font-size-base)]";
	const levels = choices.filter((choice) => choice.value !== defaultValue && choice.value.toLowerCase() !== "default");
	const following = value === defaultValue || (!value && defaultValue === "default");
	const unknown = value && !following && !levels.some((choice) => choice.value === value);
	const unavailable = availability !== "supported";
	const reportedDefault = defaultEffort?.trim().toLowerCase();
	const defaultChoice = !unavailable && reportedDefault
		? levels.find((choice) => choice.value.toLowerCase() === reportedDefault || choice.label?.toLowerCase() === reportedDefault)
		: undefined;
	return <>
		{unknown ? <OptionMenuItem disabled className={cn(rowSize, "text-muted-foreground")}>
			{availability === "unknown" ? `Current effort: ${formatEffortLabel(value)}` : `${formatEffortLabel(value)} (unavailable)`}
		</OptionMenuItem> : null}
		{!unavailable && levels.map((choice) => {
			const isDefault = choice === defaultChoice;
			const active = choice.value === value || (following && isDefault);
			return <OptionMenuItem key={choice.value} radio active={active}
				onSelect={() => onChange(isDefault && defaultValue !== null ? defaultValue : choice.value)} className={cn(rowSize, compact && !active ? "text-muted-foreground" : "text-foreground")}>
				<span className="flex-1">{choice.label || formatEffortLabel(choice.value)}</span>
				<Check aria-hidden="true" className={`ml-3 size-3 shrink-0 ${active ? "" : "invisible"}`} />
			</OptionMenuItem>;
		})}
		{unknown && defaultValue !== null ? <OptionMenuItem onSelect={() => onChange(defaultValue)}>Clear effort</OptionMenuItem> : null}
	</>;
}

export function EffortPicker(props: EffortMenuProps & { disabled?: boolean; label?: string; triggerClassName?: string; triggerVariant?: "secondary" | "ghost"; menuClassName?: string; footer?: ReactNode; /** Trigger text while following the default; "Effort" when omitted. */ followLabel?: string }) {
	const following = props.value === (props.defaultValue ?? "") || (!props.value && props.defaultValue === "default");
	const label = effortDisplayLabel({
		value: following ? "" : props.value,
		choices: props.choices,
		followLabel: props.followLabel || "Effort",
		defaultEffort: props.defaultEffort,
	});
	if (!props.choices.some((choice) => choice.value && choice.value.toLowerCase() !== "default") && (!props.value || following)) return null;
	return <OptionMenu>
		<OptionMenuTrigger variant={props.triggerVariant} disabled={props.disabled} aria-label={props.label || "Effort"} className={props.triggerClassName}>
			<span className="min-w-0 truncate">{label}</span>
		</OptionMenuTrigger>
		<OptionMenuContent align="end" className={cn("w-[min(16rem,calc(100vw-2rem))]! min-w-0! max-w-[calc(100vw-2rem)]!", props.menuClassName)}><EffortMenuItems {...props} />{props.footer ? <div className="mt-1 border-t border-border pt-1">{props.footer}</div> : null}</OptionMenuContent>
	</OptionMenu>;
}
