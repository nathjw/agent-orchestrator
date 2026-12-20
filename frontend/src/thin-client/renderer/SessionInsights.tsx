import { useEffect, useMemo, useRef, useState } from "react";
import { useInfiniteQuery, useQuery, type InfiniteData } from "@tanstack/react-query";
import { ArrowLeft, ChevronDown, ChevronRight, RefreshCw, X } from "@/components/app-icons";
import { Button } from "../../renderer/components/ui/button";
import { Input } from "../../renderer/components/ui/input";
import { clientForHost } from "../../renderer/lib/host-clients";
import { apiErrorException } from "../../renderer/lib/api-error-exception";
import { useSessionInsightsStore, type SessionInsightsTarget } from "../../renderer/stores/session-insights-store";
import { useBackNavigation } from "../../renderer/lib/back-navigation";
import {
	contextCategories,
	durationLabel,
	timelineRange,
	visibleTimeline,
	type ContextView,
	type TimelineItem,
	type TimelineView,
	type UsagePoint,
} from "./inspection-model";

import { InspectionContent, InspectionIcon, contextGroups, inspectionType, requestSourceLabel } from "./inspection-content";

const count = (n: number) => n.toLocaleString("en");
const stamp = (value?: string) => (value && Number.isFinite(Date.parse(value)) ? new Date(value).toLocaleString("en") : "Time unavailable");
const allocationLabels: Record<string, string> = {
	memoryFiles: "Memory files",
	mcpTools: "MCP tools",
	systemTools: "Tools",
	systemPromptSections: "System prompt",
	agents: "Agents",
	skills: "Skills",
};

// Kept inside Shell's main area: neither the sidebar nor another host is covered.
export function SessionInsights({ navigationKey }: { navigationKey?: string }) {
	const target = useSessionInsightsStore((s) => s.target);
	const close = useSessionInsightsStore((s) => s.close);
	useBackNavigation(Boolean(target), close, 20);
	const header = useRef<HTMLButtonElement>(null);
	const previousLocation = useRef(navigationKey);
	useEffect(() => {
		if (previousLocation.current !== navigationKey) close();
		previousLocation.current = navigationKey;
	}, [navigationKey, close]);
	useEffect(() => {
		if (!target) return;
		const trigger = document.activeElement;
		header.current?.focus();
		const key = (event: KeyboardEvent) => {
			if (event.key === "Escape") {
				event.preventDefault();
				close();
			}
		};
		document.addEventListener("keydown", key);
		// In the shell, use committed router navigation above. A blocked native
		// Back briefly changes the hash before the router restores it.
		if (navigationKey === undefined) window.addEventListener("hashchange", close);
		return () => {
			document.removeEventListener("keydown", key);
			window.removeEventListener("hashchange", close);
			if (trigger instanceof HTMLElement && trigger.isConnected) trigger.focus();
		};
	}, [target?.hostId, target?.sessionId, target?.reviewId, close, navigationKey]);
	if (!target) return null;
	const switchView = (view: "context" | "timeline") => useSessionInsightsStore.getState().open({ ...target, view });
	return (
		<section aria-label="Session inspection" className="absolute inset-0 z-30 flex min-h-0 flex-col bg-background">
			<header className="flex flex-wrap items-center gap-3 border-b border-border px-5 py-3">
				<Button ref={header} variant="quiet" size="icon-sm" aria-label="Back to conversation" onClick={close}>
					<ArrowLeft />
				</Button>
				<div className="min-w-0 flex-1">
					<h1 className="truncate text-sm font-medium">{target.title || "Session"}</h1>
					<p className="text-xs text-muted-foreground">Inspection · read only</p>
				</div>
				<nav aria-label="Inspection view" className="flex gap-1 rounded-md bg-muted/40 p-1">
					{(["context", "timeline"] as const).map((view) => (
						<Button
							key={view}
							size="sm"
							variant={target.view === view ? "secondary" : "quiet"}
							aria-current={target.view === view ? "page" : undefined}
							onClick={() => switchView(view)}
						>
							{view === "context" ? "Context" : "Timeline"}
						</Button>
					))}
				</nav>
				<Button variant="quiet" size="icon-sm" aria-label="Close inspection" onClick={close}>
					<X />
				</Button>
			</header>
			{target.view === "context" ? (
				<ContextInspector key={`${target.hostId}/${target.sessionId}/${target.reviewId ?? ""}`} {...target} />
			) : (
				<TimelineInspector key={`${target.hostId}/${target.sessionId}/${target.reviewId ?? ""}`} {...target} />
			)}
		</section>
	);
}
function ContextInspector({ hostId, sessionId, reviewId }: SessionInsightsTarget) {
	const [search, setSearch] = useState("");
	const [kind, setKind] = useState("all");
	const [selected, setSelected] = useState("");
	const query = useQuery({
		queryKey: ["session-context", hostId, sessionId, reviewId],
		retry: 1,
		staleTime: 30_000,
		queryFn: async () => {
			const client = clientForHost(hostId);
			const { data, error } = reviewId
				? await client.GET("/api/v1/reviews/{reviewId}/context", { params: { path: { reviewId } } })
				: await client.GET("/api/v1/sessions/{sessionId}/context", { params: { path: { sessionId } } });
			if (error || !data) throw apiErrorException(error, "Could not inspect context.");
			return data;
		},
	});
	const data = query.data;
	const allSources = data?.text.sources ?? [];
	const sourceGroup = (source: (typeof allSources)[number]) =>
		source.kind === "tool" && data?.text.source === "claude-native-request"
			? "definitions"
			: inspectionType(source.kind, source.role).group;
	const sources = allSources.filter(
		(source) =>
			(kind === "all" || sourceGroup(source) === kind) &&
			`${source.title} ${source.kind} ${source.text}`.toLowerCase().includes(search.toLowerCase()),
	);
	const source = sources.find((s) => s.id === selected) ?? sources[0];
	return (
		<div className="flex min-h-0 flex-1 flex-col">
			<div className="flex items-center justify-between gap-3 px-5 py-3 text-xs text-muted-foreground">
				<span>
					{data?.observedAt
						? `${data.live ? "Measured now" : "Last allocation"} · ${stamp(data.observedAt)}`
						: "Provider allocation has not been reported"}
				</span>
				<Button variant="quiet" size="sm" disabled={query.isFetching} onClick={() => void query.refetch()}>
					<RefreshCw className={query.isFetching ? "animate-spin" : ""} />
					Refresh
				</Button>
			</div>
			{query.isPending ? (
				<p role="status" className="p-5 text-sm text-muted-foreground">
					Reading context…
				</p>
			) : query.error ? (
				<ErrorNotice error={query.error} />
			) : data ? (
				<>
					<div className="max-h-[38%] overflow-auto border-b border-border px-5 pb-4">
						<Allocation data={data} />
					</div>
					<div className="grid min-h-0 flex-1 grid-cols-[minmax(200px,30%)_minmax(0,1fr)]">
						<aside className="flex min-h-0 flex-col border-r border-border p-3">
							<div className="mb-2 flex items-center justify-between text-xs font-medium">
								<span>Context records</span>
								<span className="text-muted-foreground">{sources.length} sections</span>
							</div>
							<Input
								aria-label="Search context text"
								placeholder="Search text…"
								value={search}
								onChange={(e) => setSearch(e.target.value)}
							/>
							<nav aria-label="Context sources" className="mt-2 flex flex-wrap gap-1">
								{contextGroups.map(([value, label]) => {
									const total = value === "all" ? allSources.length : allSources.filter((item) => sourceGroup(item) === value).length;
									return total ? (
										<button
											key={value}
											type="button"
											aria-pressed={kind === value}
											onClick={() => setKind(value!)}
											className={`rounded px-2 py-1 text-[11px] ${kind === value ? "bg-muted text-foreground" : "text-muted-foreground hover:bg-muted/50"}`}
										>
											{label} ({total})
										</button>
									) : null;
								})}
							</nav>
							<div className="mt-2 min-h-0 overflow-auto">
								{sources.map((item) => (
									<button
										type="button"
										key={item.id}
										onClick={() => setSelected(item.id)}
										aria-pressed={source?.id === item.id}
										className={`mb-1 w-full rounded-md px-3 py-2 text-left text-xs hover:bg-muted/50 ${source?.id === item.id ? "bg-muted" : ""}`}
									>
										<span className="flex items-center gap-2 font-medium">
											<InspectionIcon kind={item.kind} role={item.role} />
											<span className="truncate">{item.title}</span>
										</span>
										<span className="text-muted-foreground">
											{inspectionType(item.kind, item.role).label} · {count(item.bytes)} bytes{item.truncated ? " · truncated" : ""}
										</span>
									</button>
								))}
							</div>
						</aside>
						<article className="min-h-0 overflow-auto p-5">
							{source ? (
								<>
									<h2 className="mb-1 text-sm font-medium">{source.title}</h2>
									<p className="mb-4 text-xs text-muted-foreground">
										{requestSourceLabel(data.text.source)} · {stamp(data.text.observedAt)} ·{" "}
										{data.text.complete ? "References resolved" : "Partial coverage"}
									</p>
									<InspectionContent kind={source.kind} text={source.text} raw={source.raw} rawSource={source.rawSource} defaultRaw />
								</>
							) : (
								<p className="text-sm text-muted-foreground">
									{search ? "No matching text." : "This harness has not exposed recorded context text yet."}
								</p>
							)}
						</article>
					</div>
					<Warnings items={[...data.warnings, ...(data.text.warnings ?? [])]} />
				</>
			) : null}
		</div>
	);
}
function Allocation({ data }: { data: ContextView }) {
	const categories = contextCategories(data.allocation);
	const allocation = data.allocation && typeof data.allocation === "object" ? (data.allocation as Record<string, unknown>) : {};
	const total = data.usage?.contextWindow || categories.reduce((sum, item) => sum + item.tokens, 0);
	return (
		<>
			<div className="mb-3 flex flex-wrap items-baseline gap-x-4 gap-y-1">
				<h2 className="text-sm font-medium">Context allocation</h2>
				{data.usage ? (
					<span className="text-sm tabular-nums">
						{count(data.usage.contextUsed)}{" "}
						<span className="text-muted-foreground">
							of {data.usage.contextWindow ? count(data.usage.contextWindow) : "unknown"} tokens
						</span>
					</span>
				) : null}
			</div>
			{categories.length ? (
				<>
					<div className="mb-3 flex h-3 overflow-hidden rounded-full bg-muted" aria-label="Measured context allocation">
						{categories.map((item) => (
							<div
								key={item.name}
								title={`${item.name}: ${count(item.tokens)} tokens`}
								className={item.color}
								style={{ width: `${total > 0 ? Math.min(100, (item.tokens / total) * 100) : 0}%` }}
							/>
						))}
					</div>
					<div className="grid grid-cols-2 gap-x-8 gap-y-1 text-xs xl:grid-cols-3">
						{categories.map((item) => (
							<div key={item.name} className="flex items-center gap-2 py-1">
								<i className={`size-2 rounded-full ${item.color}`} />
								<span className="min-w-0 flex-1 truncate">{item.name}</span>
								<span className="tabular-nums">{count(item.tokens)}</span>
								<span className="w-10 text-right text-muted-foreground">{total ? Math.round((item.tokens / total) * 100) : 0}%</span>
							</div>
						))}
					</div>
				</>
			) : (
				<>
					<div className="mb-2 h-3 overflow-hidden rounded-full bg-muted" aria-label="Reported context usage">
						<div
							className="h-full bg-blue-400"
							style={{
								width: `${data.usage?.contextWindow ? Math.min(100, (data.usage.contextUsed / data.usage.contextWindow) * 100) : 0}%`,
							}}
						/>
					</div>
					<p className="text-xs text-muted-foreground">
						This harness reports the total without token categories. The breakdown below uses recorded text bytes.
					</p>
				</>
			)}
			<RecordedTextAllocation sources={data.text.sources} initiallyOpen={!categories.length} />
			<div className="mt-3 flex flex-wrap gap-x-5 gap-y-2">
				{Object.entries(allocation)
					.filter(([key, value]) => key !== "categories" && key !== "gridRows" && Array.isArray(value))
					.map(([key, value]) => (
						<details key={key} className="min-w-48 max-w-full text-xs">
							<summary className="cursor-pointer text-muted-foreground">
								{allocationLabels[key] ??
									key
										.replace(/([A-Z])/g, " $1")
										.toLowerCase()
										.replace(/^./, (letter) => letter.toUpperCase())}{" "}
								({(value as unknown[]).length})
							</summary>
							<ul className="mt-2 max-h-44 overflow-auto rounded-md bg-muted/30 p-3">
								{(value as unknown[]).map((entry, index) => {
									const row = entry && typeof entry === "object" ? (entry as Record<string, unknown>) : {};
									const label = row.name ?? row.path ?? row.agentType ?? row.skillName ?? `Entry ${index + 1}`;
									return (
										<li key={index} className="flex items-baseline justify-between gap-4 py-1">
											<span className="break-all">{String(label)}</span>
											{typeof row.tokens === "number" ? (
												<span className="shrink-0 tabular-nums text-muted-foreground">{count(row.tokens)} tokens</span>
											) : null}
										</li>
									);
								})}
							</ul>
						</details>
					))}
			</div>
		</>
	);
}
function RecordedTextAllocation({ sources, initiallyOpen = false }: { sources: ContextView["text"]["sources"]; initiallyOpen?: boolean }) {
	const [open, setOpen] = useState(initiallyOpen);
	const groups = new Map<string, { kind: string; bytes: number; records: number }>();
	for (const source of sources) {
		const type = inspectionType(source.kind, source.role);
		const old = groups.get(type.label) ?? { kind: source.kind, bytes: 0, records: 0 };
		old.bytes += new TextEncoder().encode(source.text).length;
		old.records++;
		groups.set(type.label, old);
	}
	const total = [...groups.values()].reduce((n, g) => n + g.bytes, 0);
	return (
		<details className="mt-3 text-xs" open={open} onToggle={(event) => setOpen(event.currentTarget.open)}>
			<summary className="cursor-pointer text-muted-foreground">Recorded text by type · {count(total)} UTF-8 bytes</summary>
			<p className="my-2 text-[11px] text-muted-foreground">
				Size of the text records below, not token allocation. Missing native records are not counted.
			</p>
			<div className="grid grid-cols-2 gap-x-6 gap-y-2">
				{[...groups]
					.sort((a, b) => b[1].bytes - a[1].bytes)
					.map(([label, g]) => (
						<div key={label} className="flex items-center gap-2">
							<InspectionIcon kind={g.kind} />
							<span className="flex-1">
								{label} ({g.records})
							</span>
							<span className="tabular-nums text-muted-foreground">{count(g.bytes)} B</span>
						</div>
					))}
			</div>
		</details>
	);
}
function TimelineInspector({ hostId, sessionId, reviewId }: SessionInsightsTarget) {
	const [expanded, setExpanded] = useState<Set<string>>(new Set());
	const [selected, setSelected] = useState("");
	const [filter, setFilter] = useState("");
	const [zoom, setZoom] = useState(1);
	const [scrollTop, setScrollTop] = useState(0);
	const scroller = useRef<HTMLDivElement>(null);
	const [viewportWidth, setViewportWidth] = useState(0);
	const [now, setNow] = useState(Date.now());
	useEffect(() => {
		const timer = setInterval(() => setNow(Date.now()), 1000);
		return () => clearInterval(timer);
	}, []);
	const query = useInfiniteQuery<TimelineView, Error, InfiniteData<TimelineView, number>, string[], number>({
		queryKey: ["session-timeline", hostId, sessionId, reviewId ?? ""],
		initialPageParam: 0,
		retry: 1,
		refetchInterval: (query) =>
			query.state.data?.pages.some((page) =>
				page.items.some((item) => !item.endedAt && ["queued", "running", "pending"].includes(item.status)),
			)
				? 5000
				: false,
		queryFn: async ({ pageParam }) => {
			const client = clientForHost(hostId);
			const query = pageParam ? { before: pageParam } : {};
			const { data, error } = reviewId
				? await client.GET("/api/v1/reviews/{reviewId}/timeline", { params: { path: { reviewId }, query } })
				: await client.GET("/api/v1/sessions/{sessionId}/timeline", { params: { path: { sessionId }, query } });
			if (error || !data) throw apiErrorException(error, "Could not load timeline.");
			return data;
		},
		getNextPageParam: (last) => (last.hasMore && last.oldestSequence > 0 ? last.oldestSequence : undefined),
	});
	useEffect(() => {
		const node = scroller.current;
		if (!node) return;
		const measure = () => setViewportWidth(node.clientWidth);
		measure();
		if (typeof ResizeObserver === "undefined") return;
		const observer = new ResizeObserver(measure);
		observer.observe(node);
		return () => observer.disconnect();
	}, [query.isPending]);
	const items = useMemo(() => {
		const map = new Map<string, TimelineItem>();
		for (const page of [...(query.data?.pages ?? [])].reverse()) for (const item of page.items) map.set(item.id, item);
		return [...map.values()].sort((a, b) => Date.parse(a.startedAt) - Date.parse(b.startedAt));
	}, [query.data]);
	const rows = useMemo(() => visibleTimeline(items, expanded, filter), [items, expanded, filter]);
	const range = timelineRange(items, now);
	const span = range.end - range.start;
	const item = items.find((i) => i.id === selected);
	const selectedText =
		item?.text ||
		(item?.kind === "request"
			? items
					.filter((child) => child.parentId === item.id && ["user", "user_request"].includes(child.kind))
					.map((child) => child.text)
					.filter(Boolean)
					.join("\n\n")
			: "");
	const first = Math.max(0, Math.floor(scrollTop / 36) - 10),
		last = Math.min(rows.length, first + 65);
	const usage = query.data?.pages[0]?.usage ?? [];
	const toggle = (id: string) =>
		setExpanded((current) => {
			const next = new Set(current);
			if (next.has(id)) next.delete(id);
			else next.add(id);
			return next;
		});
	return (
		<div className="flex min-h-0 flex-1 flex-col">
			<div className="flex flex-wrap items-center gap-3 px-5 py-3">
				<Input
					className="max-w-64"
					aria-label="Filter timeline"
					placeholder="Find a request or tool…"
					value={filter}
					onChange={(e) => {
						setFilter(e.target.value);
						setScrollTop(0);
					}}
				/>
				<Button
					variant="quiet"
					size="sm"
					onClick={() => setExpanded(new Set(items.filter((i) => ["request", "model_request"].includes(i.kind)).map((i) => i.id)))}
				>
					Expand requests
				</Button>
				<Button variant="quiet" size="sm" onClick={() => setExpanded(new Set())}>
					Collapse
				</Button>
				<label className="ml-auto flex items-center gap-2 text-xs text-muted-foreground">
					Zoom
					<select className="rounded bg-muted px-2 py-1" value={zoom} onChange={(e) => setZoom(Number(e.target.value))}>
						{[1, 2, 4, 8].map((value) => (
							<option key={value} value={value}>
								{value}×
							</option>
						))}
					</select>
				</label>
				<Button
					variant="quiet"
					size="icon-sm"
					aria-label="Refresh timeline"
					disabled={query.isFetching}
					onClick={() => void query.refetch()}
				>
					<RefreshCw className={query.isFetching ? "animate-spin" : ""} />
				</Button>
			</div>
			{query.error ? <ErrorNotice error={query.error} /> : null}
			{query.isPending ? (
				<p role="status" className="p-5 text-sm text-muted-foreground">
					Loading timeline…
				</p>
			) : (
				<>
					<div className="flex min-h-0 flex-1 flex-col lg:flex-row">
						<div className="flex min-h-0 min-w-0 flex-1 flex-col">
							<div
								ref={scroller}
								data-testid="timeline-scroller"
								className="min-h-44 flex-1 overflow-auto border-y border-border"
								onScroll={(event) => setScrollTop(event.currentTarget.scrollTop)}
							>
								<div style={{ minWidth: "100%", width: viewportWidth ? 280 + Math.max(120, viewportWidth - 280) * zoom : "100%" }}>
									<div className="sticky top-0 z-20 flex h-9 bg-background text-[11px] text-muted-foreground">
										<div className="sticky left-0 z-20 w-[280px] shrink-0 bg-background px-4 py-2">
											{items.length} events · {durationLabel(span)}
										</div>
										<div className="relative flex-1">
											{[0, 0.25, 0.5, 0.75, 1].map((f) => (
												<span
													key={f}
													className="absolute whitespace-nowrap py-2"
													style={{ left: `${f * 100}%`, transform: f ? `translateX(-${f === 1 ? 100 : 50}%)` : undefined }}
												>
													{durationLabel(span * f)}
												</span>
											))}
										</div>
									</div>
									<div style={{ height: first * 36 }} />
									{rows.slice(first, last).map(({ item: row, depth, children }) => {
										const start = Math.max(0, ((Date.parse(row.startedAt) - range.start) / span) * 100);
										const end = row.endedAt ? Date.parse(row.endedAt) : now;
										const width = Math.max(0.25, ((end - Date.parse(row.startedAt)) / span) * 100);
										const running = !row.endedAt;
										return (
											<div
												key={row.id}
												className={`flex h-9 items-center text-xs ${selected === row.id ? "bg-muted/70" : "hover:bg-muted/30"}`}
											>
												<div
													className="sticky left-0 z-10 flex h-full w-[280px] shrink-0 items-center gap-1 bg-background px-3"
													style={{ paddingLeft: 12 + Math.min(depth, 5) * 12 }}
												>
													<button
														type="button"
														aria-label={`${expanded.has(row.id) ? "Collapse" : "Expand"} ${row.title}`}
														disabled={!children}
														onClick={() => toggle(row.id)}
														className="flex size-5 shrink-0 items-center justify-center disabled:invisible"
													>
														{expanded.has(row.id) ? <ChevronDown className="size-3" /> : <ChevronRight className="size-3" />}
													</button>
													<button
														type="button"
														className="min-w-0 flex-1 truncate text-left"
														onClick={() => setSelected(row.id)}
														title={row.title}
													>
														<span className="flex items-center gap-2">
															<InspectionIcon kind={row.kind} role={row.role} />
															<span className="truncate">{row.title || inspectionType(row.kind).label}</span>
														</span>
													</button>
													{running ? <span className="size-1.5 shrink-0 animate-pulse rounded-full bg-status-working" /> : null}
												</div>
												<button
													type="button"
													aria-label={`${row.kind}: ${row.title}`}
													onClick={() => setSelected(row.id)}
													className="relative h-full flex-1 overflow-hidden text-left"
												>
													<span
														className={`absolute top-2 h-5 min-w-1 rounded ${["request", "model_request"].includes(row.kind) ? "bg-blue-400/40" : row.kind === "subagent" ? "bg-violet-400/70" : row.status === "failed" ? "bg-destructive/60" : row.kind === "thinking" ? "bg-amber-400/60" : ["assistant", "assistant_response"].includes(row.kind) ? "bg-emerald-400/60" : "bg-muted-foreground/35"} ${running ? "animate-pulse" : ""}`}
														style={{ left: `${Math.min(start, 99.5)}%`, width: `${Math.min(width, 100 - start)}%` }}
													/>
												</button>
											</div>
										);
									})}
									<div style={{ height: Math.max(0, rows.length - last) * 36 }} />
								</div>
								{!rows.length ? (
									<p className="p-5 text-sm text-muted-foreground">{filter ? "No matching events." : "No recorded requests yet."}</p>
								) : null}
							</div>
							<UsageCharts points={usage} start={range.start} end={range.end} />
							<div className="flex items-center justify-between gap-3 px-5 py-2 text-xs text-muted-foreground">
								<span>Blue requests · green responses · amber thinking · purple harness agents · gray tools.</span>
								{query.hasNextPage ? (
									<Button variant="quiet" size="sm" disabled={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()}>
										Load older
									</Button>
								) : null}
							</div>
						</div>
						<aside className="min-h-0 w-full overflow-auto border-l border-border p-5 lg:w-[34%] lg:min-w-72">
							{item ? (
								<>
									<h2 className="text-sm font-medium">{item.title}</h2>
									<p className="mt-2 text-xs text-muted-foreground">
										{inspectionType(item.kind, item.role).label} · {item.status} ·{" "}
										{durationLabel((item.endedAt ? Date.parse(item.endedAt) : now) - Date.parse(item.startedAt))}
									</p>
									<p className="mt-1 text-xs text-muted-foreground">{stamp(item.startedAt)}</p>
									{item.truncated ? <p className="mt-2 text-xs text-status-needs-you">Detail is truncated.</p> : null}
									<InspectionContent
										kind={item.kind}
										text={selectedText}
										raw={item.raw}
										rawSource={item.rawSource}
										detail={item.detail}
										resultText={
											items.some((child) => child.parentId === item.id && child.kind === "tool_result")
												? items
														.filter((child) => child.parentId === item.id && child.kind === "tool_result")
														.map((child) => child.text)
														.filter(Boolean)
														.join("\n\n")
												: undefined
										}
									/>
								</>
							) : (
								<p className="text-sm text-muted-foreground">Select a request, response or tool to inspect its recorded details.</p>
							)}
						</aside>
					</div>
					<Warnings items={query.data?.pages.flatMap((page) => page.warnings) ?? []} />
				</>
			)}
		</div>
	);
}
function UsageCharts({ points, start, end }: { points: UsagePoint[]; start: number; end: number }) {
	const context = points.filter((p) => p.contextReported);
	const costs = points.filter((p) => p.cost != null && p.currency === "USD");
	if (!context.length && !costs.length)
		return (
			<p className="px-5 py-3 text-xs text-muted-foreground">
				No measured usage history yet. New readings are recorded without waking the agent.
			</p>
		);
	const graphs = [
		{ title: "Context tokens", data: context, value: (p: UsagePoint) => p.contextUsed, color: "#60a5fa" },
		{ title: "Claude session USD", data: costs, value: (p: UsagePoint) => p.cost ?? 0, color: "#a78bfa" },
	];
	return (
		<div className="grid grid-cols-2 gap-4 border-b border-border px-5 py-3">
			{graphs.map((graph) => {
				const max = Math.max(1, ...graph.data.map(graph.value));
				return (
					<div key={graph.title}>
						<p className="mb-1 text-[11px] text-muted-foreground">{graph.title} · measured points</p>
						<svg
							viewBox="0 0 500 55"
							className="h-14 w-full overflow-visible"
							role="img"
							aria-label={`${graph.title} over time`}
							preserveAspectRatio="none"
						>
							<line x1="0" x2="500" y1="50" y2="50" stroke="currentColor" className="text-border" />
							{graph.data
								.filter((p) => Date.parse(p.at) >= start && Date.parse(p.at) <= end)
								.map((p, i) => (
									<circle
										key={`${p.at}/${i}`}
										cx={((Date.parse(p.at) - start) / (end - start)) * 500}
										cy={50 - (graph.value(p) / max) * 45}
										r="2.5"
										fill={graph.color}
									>
										<title>
											{stamp(p.at)}: {graph.value(p).toLocaleString("en")} {graph.title}
											{p.epochKnown ? ` · ${p.sourceEpoch}` : " · source query unidentified"}
										</title>
									</circle>
								))}
						</svg>
					</div>
				);
			})}
			<p className="col-span-2 text-[10px] text-muted-foreground">
				Cost is cumulative for the native session, including resumed queries. It is not a per-tool charge. Gaps and unobserved history are
				not estimated.
			</p>
		</div>
	);
}
function Warnings({ items }: { items: string[] }) {
	const unique = [...new Set(items)];
	return unique.length ? (
		<details className="shrink-0 border-t border-border px-5 py-2 text-xs text-muted-foreground">
			<summary className="cursor-pointer">Coverage notes ({unique.length})</summary>
			<ul className="mt-2 max-h-24 list-disc overflow-auto pl-4">
				{unique.map((item) => (
					<li key={item}>{item}</li>
				))}
			</ul>
		</details>
	) : null;
}
function ErrorNotice({ error }: { error: unknown }) {
	return (
		<p role="alert" className="mx-5 my-2 rounded-md bg-destructive/10 p-3 text-sm text-destructive">
			{error instanceof Error ? error.message : "Could not load inspection data."}
		</p>
	);
}
