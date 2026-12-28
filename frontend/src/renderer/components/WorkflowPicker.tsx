import { implementationLabel } from "../../../../packages/product-ui/src/workflow-default";
import { presentationText } from "../lib/workflow-outputs";
import { useLayoutEffect, useRef, useState } from "react";
import type { WorkflowChoices } from "../lib/workflow-choices";
import { PlanningAgentSettings, taskInputSummary } from "./WorkflowBriefing";
import { type Catalogue, familyOf, versionOf, workflowName } from "../lib/workflow-definitions";
import { useBackNavigation } from "../lib/back-navigation";
import { ArrowLeft, Check, ChevronsUpDown, History } from "./app-icons";
import { Popover, PopoverContent, PopoverTrigger } from "./ui/popover";
import { Input } from "./ui/input";

type Props = {
	choices: WorkflowChoices;
	catalogue?: Catalogue;
	label: string;
	value: string;
	onChange: (ref: string) => void;
	placeholder?: string;
 defaultRef?: string;
	compact?: boolean;
	disabled?: boolean;
	allowReselect?: boolean;
	status?: string;
};

export function WorkflowPicker({ defaultRef, catalogue, choices, label, value, onChange, disabled, compact, placeholder, status, allowReselect }: Props) {
	const [open, setOpen] = useState(false);
	const [unavailable, showUnavailable] = useState(false);
	const [history, setHistory] = useState("");
	const [search, setSearch] = useState("");
	const input = useRef<HTMLInputElement>(null);
	const previous = useRef<{ id: string; search: string; unavailable: boolean; top: number } | undefined>(undefined);
	const list = useRef<HTMLDivElement>(null);
	const { families, byRef, names } = choices;
	const current = byRef.get(value);
	const family = families.find(f => f.best.id === familyOf(value));
	const latest = family?.best;
	const version = versionOf(value);
	const issues = [current?.definition.family?.archived && "Archived", current?.blocked].filter(Boolean).join(" · ");
	const hint = status || issues || (value && !current ? "Missing" :
		latest && !latest.blocked && !latest.manual && latest.version > version ? "v" + latest.version + " available" : "");
	const name = value === defaultRef ? implementationLabel : value ? current?.name || workflowName(value) : placeholder ?? "Default";
	const duplicate = (names.get(name.toLowerCase()) ?? 0) > 1;
	const query = search.trim().toLowerCase();
	const exact = query.includes("@");
	const precise = byRef.has(search.trim());
	const showDefault = !defaultRef && !placeholder && !history && "default".includes(query);
	const visible = (open ? families : []).flatMap(({ best, versions }) => {
		if ((history && history !== best.id) || (!query && !history && !unavailable && best.blocked)) return [];
		const rows = history || exact ? versions : [best];
		return rows.filter(row => exact ? (precise ? row.ref === search.trim() : row.ref.toLowerCase() === query) :
			[row.ref, row.name, row.ref === defaultRef && implementationLabel, row.origin, row.description, "v" + row.version].join(" ").toLowerCase().includes(query))
			.map(row => ({ row, best, versions }));
	});
	useLayoutEffect(() => {
		if (history || !open || !previous.current || !list.current) return;
		const { id, top } = previous.current;
		previous.current = undefined;
		list.current.scrollTop = top;
		const source = Array.from(list.current.querySelectorAll<HTMLButtonElement>("[data-history]"))
			.find(button => button.dataset.history === id);
		(source ?? input.current)?.focus({ preventScroll: true });
	}, [history, open]);
	function page(id: string) {
		if (id) previous.current = { id, search, unavailable, top: list.current?.scrollTop ?? 0 };
		setHistory(id);
		showUnavailable(!id && !!previous.current?.unavailable);
		setSearch(id ? "" : previous.current?.search ?? "");
		input.current?.focus();
		if (list.current) list.current.scrollTop = 0;
	}
	function select(ref: string) {
		setOpen(false);
		if (allowReselect || value !== ref) onChange(ref);
	}
	const back = () => history ? page("") : setOpen(false);
	useBackNavigation(open && !disabled, back, 110);
	const style = "flex min-w-0 w-full items-center gap-2 rounded-md px-2 py-1.5 text-left enabled:hover:bg-muted focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring aria-pressed:bg-muted disabled:text-muted-foreground";
	return <div className="min-w-0 max-w-full">
		<Popover open={open && !disabled} onOpenChange={next => { if (next) { previous.current = undefined; page(""); } setOpen(next); }}>
			<PopoverTrigger asChild>
				<button type="button" aria-label={label} aria-description={[name, value, hint].filter(Boolean).join(" · ")} data-workflow-picker value={value} disabled={disabled}
					title={[name, value, hint].filter(Boolean).join(" · ")}
					className={"flex w-full min-w-0 items-center gap-1.5 rounded-md px-2 py-1 text-foreground hover:bg-muted disabled:opacity-70 " +
						(compact ? "max-w-64 text-xs" : "max-w-96 border border-border bg-background text-sm")}>
					<span className="min-w-0 flex-1 truncate text-left">{name}{duplicate && current && " · " + (current.origin === "Built-in" ? current.origin : current.id)}</span>
					{value !== defaultRef && !!version && <span className="text-xs text-muted-foreground">v{version}</span>}
					<ChevronsUpDown className="size-3.5 shrink-0" />
				</button>
			</PopoverTrigger>
			<PopoverContent align="start" aria-label={label + " choices"} collisionPadding={8}
				className="flex max-h-[min(30rem,var(--radix-popover-content-available-height))] w-[min(24rem,calc(100vw-16px))] flex-col gap-1 p-1.5 text-sm [overflow-wrap:anywhere]"
				onCloseAutoFocus={event => {
					// The selected workflow can move focus to a missing input.
					if (document.activeElement?.hasAttribute("data-workflow-fix")) event.preventDefault();
				}}
				onOpenAutoFocus={event => { event.preventDefault(); input.current?.focus(); }}
				onEscapeKeyDown={event => { event.preventDefault(); event.stopPropagation(); back(); }}
				onKeyDown={event => {
					event.stopPropagation();
					if (event.nativeEvent.isComposing) return;
					const rows = Array.from(list.current?.querySelectorAll<HTMLButtonElement>("button:enabled") ?? []);
					if (event.key === "Enter" && event.target === input.current) {
						event.preventDefault();
						rows.find(row => row.hasAttribute("aria-pressed"))?.click();
					}
					if (!["ArrowDown", "ArrowUp"].includes(event.key)) return;
					event.preventDefault();
					const index = rows.indexOf(event.target as HTMLButtonElement);
					const next = index + (event.key === "ArrowDown" ? 1 : -1);
					(next === -1 || next === rows.length ? input.current : rows.at(next < 0 ? -1 : next))?.focus();
				}}>
				{history && <div className="flex items-center gap-2">
					<button type="button" className={style + " w-auto! shrink-0"} onClick={() => page("")}><ArrowLeft className="size-4"/> All workflows</button>
					<strong className="truncate">{families.find(f => f.best.id === history)?.best.name}</strong>
				</div>}
				<Input ref={input} type="search" aria-label="Search workflows and versions" placeholder={history ? "Search versions" : "Search by name or exact ID"}
					className="h-8 shrink-0" value={search} onChange={e => setSearch(e.target.value)} />
				{value && <p className="px-2 py-1 text-xs text-muted-foreground">Selected · {value}{hint && " · " + hint}</p>}
				<div className="min-h-0 overflow-y-auto overscroll-contain" ref={list}>
					{showDefault && <button className={style} type="button" aria-pressed={!value} onClick={() => select("")}>
						Default {!value && <Check className="ml-auto size-4" />}
					</button>}
					{!visible.length && !showDefault && <p className="p-2 text-muted-foreground">No matching workflows.</p>}
					{visible.map(({ row, best, versions }) => <div key={row.ref} className="border-t border-border/60 py-0.5">
						<button className={style} type="button" disabled={!!row.blocked} aria-pressed={row.ref === value}
							value={row.ref} onClick={() => select(row.ref)}>
							<span className="min-w-0 flex-1">
								<span className="font-medium">{history ? "Version " + row.version : row.ref === defaultRef ? implementationLabel : row.name}</span>
								<span className="ml-1.5 text-xs text-muted-foreground">{history ? row.ref : row.origin}</span>
								<span className="block text-xs text-muted-foreground">
									{row.blocked || row.manual || (history ? row === best ? "Latest compatible" : row.ref === value ? "Current selection" : "Published" : row.description)}
								</span>
								{!row.blocked && <span className="block text-xs">{taskInputSummary(row.definition)}</span>}
								{!row.blocked && <span className="block text-xs">{presentationText(row.definition)}</span>}
								{!history && <span className="block text-xs text-muted-foreground">{row.ref}</span>}
							</span>
							{row.ref === value && <Check className="size-4 shrink-0" />}
							{!history && row.ref !== defaultRef && <span className="rounded bg-muted px-1.5 text-xs">v{row.version}</span>}
						</button>
						{catalogue && !row.blocked && <PlanningAgentSettings definition={row.definition} catalogue={catalogue} />}
						{!history && versions.length > 1 && <button type="button" className="flex items-center gap-1 rounded px-2 py-1 text-xs text-muted-foreground hover:text-foreground hover:underline"
							data-history={row.id} aria-label={"Choose another version of " + row.name + " · " + row.id} onClick={() => page(row.id)}>
							<History className="size-3.5" />Choose another version
						</button>}
					</div>)}
					{!history && !query && families.some(f => f.best.blocked) && <button type="button"
						className="rounded px-2 py-1 text-xs text-muted-foreground hover:underline" aria-expanded={unavailable}
						onClick={() => { showUnavailable(!unavailable); input.current?.focus(); }}>
						{unavailable ? "Hide unavailable workflows" : "Why are some unavailable?"}
					</button>}
				</div>
			</PopoverContent>
		</Popover>
		{hint && <p className={"mt-0.5 text-xs text-muted-foreground [overflow-wrap:anywhere]" + (open ? " invisible" : "")}>{hint}</p>}
	</div>;
}
