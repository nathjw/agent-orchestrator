import type { ReactNode } from "react";
import { Check } from "../../renderer/components/app-icons";
import type { ThemePreference } from "../../renderer/lib/theme";
import { cn } from "../../renderer/lib/utils";
import { useUiStore } from "../../renderer/stores/ui-store";
import { chatWidths, setChatWidth, useChatWidth } from "./chat-width";

function AppearanceOption({ name, label, checked, onChange, children }: {
	name: string;
	label: string;
	checked: boolean;
	onChange: () => void;
	children: ReactNode;
}) {
	return (
		<label className="relative min-w-0">
			<input type="radio" name={name} checked={checked} onChange={onChange}
				className="peer absolute inset-0 size-full cursor-pointer opacity-0" />
			<span className={cn(
				"pointer-events-none flex flex-col gap-2 rounded-lg border p-2 text-sm font-medium peer-focus-visible:ring-2 peer-focus-visible:ring-ring peer-focus-visible:ring-offset-2 peer-focus-visible:ring-offset-card",
				checked ? "border-foreground bg-muted" : "border-border peer-hover:border-muted-foreground",
			)}>
				{children}
				<span className="flex items-center justify-between gap-1 px-1">
					{label}
					{checked && <Check aria-hidden="true" className="size-4 shrink-0" />}
				</span>
			</span>
		</label>
	);
}

function ThemePreview({ theme }: { theme: ThemePreference }) {
	return (
		<span aria-hidden="true" className="relative h-24 overflow-hidden rounded-md border border-border">
			{(["light", "dark"] as const).map((mode) => (theme === "system" || theme === mode) && (
				<span key={mode} className={cn(
					"absolute inset-0 flex",
					mode === "light" ? "bg-white text-zinc-800" : "bg-zinc-900 text-zinc-100",
					theme === "system" && mode === "dark" && "[clip-path:polygon(60%_0,100%_0,100%_100%,40%_100%)]",
				)}>
					<span className="flex w-1/4 flex-col gap-2 bg-current/5 px-2 py-3">
						<span className="h-1 rounded-full bg-current/40" />
						<span className="h-1 w-3/4 rounded-full bg-current/20" />
						<span className="h-1 rounded-full bg-current/20" />
					</span>
					<span className="flex flex-1 flex-col gap-1.5 p-3">
						<span className="h-4 w-3/5 self-end rounded-md bg-current/15" />
						<span className="mt-1 h-1 rounded-full bg-current/60" />
						<span className="h-1 w-2/3 rounded-full bg-current/40" />
						<span className="mt-auto h-5 rounded-md border border-current/20" />
					</span>
				</span>
			))}
		</span>
	);
}

const themes = [
	{ value: "system", label: "System" },
	{ value: "light", label: "Light" },
	{ value: "dark", label: "Dark" },
] as const;

const previewWidths = { normal: "w-1/2", wide: "w-2/3", wider: "w-5/6", full: "w-full" };

export function Appearance() {
	const theme = useUiStore((state) => state.themePreference);
	const setTheme = useUiStore((state) => state.setThemePreference);
	const width = useChatWidth();
	return (
		<div className="space-y-6">
			<fieldset>
				<legend className="mb-2 text-sm font-semibold">Theme</legend>
				<div className="grid grid-cols-3 gap-3">
					{themes.map(({ value, label }) => (
						<AppearanceOption key={value} name="theme" label={label}
							checked={theme === value} onChange={() => setTheme(value)}>
							<ThemePreview theme={value} />
						</AppearanceOption>
					))}
				</div>
			</fieldset>
			<fieldset>
				<legend className="text-sm font-semibold">Chat width</legend>
				<p className="mb-3 mt-1 text-sm text-muted-foreground">Applies to messages, the composer and expanded Markdown files.</p>
				<div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
					{chatWidths.map(({ value, label }) => (
						<AppearanceOption key={value} name="chat-width" label={label}
							checked={width.value === value} onChange={() => setChatWidth(value)}>
							<span aria-hidden="true" className="flex h-20 items-center justify-center rounded-md border border-border bg-background px-2">
								<span className={cn("flex flex-col gap-1.5", previewWidths[value])}>
									<span className="h-1 rounded-full bg-foreground/60" />
									<span className="h-1 rounded-full bg-foreground/40" />
									<span className="h-1 w-2/3 rounded-full bg-foreground/40" />
									<span className="mt-1 h-4 rounded border border-foreground/30 bg-muted" />
								</span>
							</span>
						</AppearanceOption>
					))}
				</div>
			</fieldset>
		</div>
	);
}
