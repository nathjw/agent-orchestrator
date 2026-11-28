import { focusManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, renderHook, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { SessionPRReference, SessionPRSummary } from "../../renderer/hooks/useSessionScmSummary";
import { prStackQueryKey } from "../../renderer/hooks/usePRStack";
import { noPRDetails, prDisplayKey } from "../../renderer/lib/pr-display";
import { appI18n } from "../../renderer/i18n";
import type { PRStack } from "../../renderer/lib/pr-stack";
import { TaskPRStacks } from "./TaskPRStacks";
import { BOARD_STACK_REFRESH_MS, groupTaskPRs, useTaskPRStacks } from "./task-pr-stacks";

const mocks = vi.hoisted(() => ({ get: vi.fn(), host: vi.fn() }));
vi.mock("../../renderer/lib/host-clients", () => ({ clientForSessionHost: (host: string) => { mocks.host(host); return { GET: mocks.get }; } }));
vi.mock("../../renderer/components/ProductExternalLink", () => ({
	ProductExternalLink: ({ ariaLabel, stopPropagation, ...props }: { ariaLabel: string; stopPropagation?: boolean }) => <a aria-label={ariaLabel} {...props} onClick={stopPropagation ? (event) => event.stopPropagation() : undefined} />,
}));
const pr = (number: number, overrides: Partial<SessionPRSummary> = {}): SessionPRSummary => ({
	...noPRDetails(), url: `https://github.com/acme/repo/pull/${number}`, number, title: `Change ${number}`, state: "open", provider: "github", repo: "acme/repo", author: "ada", sourceBranch: `layer-${number}`, targetBranch: "main", headSha: `head-${number}`, additions: 1, deletions: 0, changedFiles: 1,
	ci: { state: "passing", autoInjectCI: true, failingChecks: [], checks: [] }, review: { decision: "none", hasUnresolvedHumanComments: false, unresolvedBy: [] }, mergeability: { state: "mergeable", reasons: [], prUrl: "" }, updatedAt: "2026-11-28T00:00:00Z", ...overrides,
});
const reference = (number: number): SessionPRReference => ({ url: pr(number).url, number, provider: "github", repo: "acme/repo", host: "github.com" });
const stack = (prs: SessionPRSummary[], overrides: Partial<PRStack> = {}): PRStack => ({
	number: 7, url: "https://github.com/acme/repo/stack/7", baseBranch: "main", open: true,
	layers: prs.map((pr) => ({ number: pr.number, url: pr.url, title: pr.title, state: pr.state, headBranch: pr.sourceBranch, headSha: pr.headSha })), ...overrides,
});
const read = (value: PRStack, time = 1) => ({ sourceKey: prDisplayKey(value.layers[0]), data: { stack: value }, dataUpdatedAt: time });

describe("task PR stack grouping", () => {
	it("keeps provider merge order across merged, draft and open layers and separates other PRs", () => {
		const prs = [pr(90), pr(12, { state: "merged" }), pr(3, { state: "draft" }), pr(20)];
		const result = groupTaskPRs(prs, [read(stack([prs[1], prs[2], prs[3]]))]);
		expect(result.stacks[0].layers.map((pr) => pr.number)).toEqual([12, 3, 20]);
		expect(result.others.map((pr) => pr.number)).toEqual([90]);
		expect(result.ordered.map((pr) => pr.number)).toEqual([12, 3, 20, 90]);
	});
	it("deduplicates a stack and prefers the newest provider snapshot", () => {
		const result = groupTaskPRs([pr(1), pr(2)], [read(stack([pr(2), pr(1)]), 1), read(stack([pr(1), pr(2)]), 2)]);
		expect(result.stacks).toHaveLength(1);
		expect(result.stacks[0].layers.map((pr) => pr.number)).toEqual([1, 2]);
	});
	it("reconciles newer no-stack membership while preserving unknown reads and later recovery", () => {
		const prs = [pr(1), pr(2)], known = stack([pr(99), ...prs]);
		const empty = { sourceKey: prDisplayKey(pr(2)), data: {}, dataUpdatedAt: 2 };
		const result = groupTaskPRs(prs, [read(known), empty]);
		expect(result.stacks[0].layers.map((layer) => layer.number)).toEqual([99, 1]);
		expect(result.others).toEqual([pr(2)]);
		expect(groupTaskPRs(prs, [read(known), { ...empty, data: undefined }]).stacks).toEqual([known]);
		expect(groupTaskPRs(prs, [empty, read(stack([pr(2), pr(1)]), 3)]).others).toEqual([]);
		expect(groupTaskPRs(prs, [read(known), read(stack([pr(99)]), 3)]).stacks).toEqual([]);
	});
	it("keeps same-number stacks and PRs in different repositories distinct", () => {
		const a = pr(1), b = pr(1, { url: "https://github.com/other/repo/pull/1", repo: "other/repo" });
		const result = groupTaskPRs([a, b, pr(2)], [read(stack([a])), read(stack([b], { url: "https://github.com/other/repo/stack/7" }))]);
		expect(result.stacks).toHaveLength(2);
		expect(result.others.map((pr) => pr.number)).toEqual([2]);
		expect(result.ordered).toEqual([a, b, pr(2)]);
	});
	it("retains external dependencies and matches linked references without promoting them to tracked PRs", () => {
		const linked = reference(2);
		const result = groupTaskPRs([pr(3), linked], [read(stack([pr(1), pr(2), pr(3)]))]);
		expect(result.stacks[0].layers).toHaveLength(3);
		expect(result.linked.has(prDisplayKey(pr(1)))).toBe(false);
		expect(result.linked.get(prDisplayKey(linked))).toEqual(linked);
		expect(result.others).toEqual([]);
	});
	it("deduplicates URL variants while retaining tracked details over references", () => {
		const result = groupTaskPRs([pr(1), { ...reference(1), url: `${pr(1).url}?tab=files` }], [read(stack([pr(1)]))]);
		expect([...result.linked.values()]).toEqual([pr(1)]);
	});
	it("retains closed stacks and ignores stacks unrelated to this task", () => {
		const result = groupTaskPRs([pr(1)], [read(stack([pr(1)], { open: false })), read(stack([pr(2)], { url: "https://github.com/acme/repo/stack/8" }))]);
		expect(result.stacks).toHaveLength(1);
		expect(result.stacks[0].open).toBe(false);
	});
	it("preserves every PR when membership is unknown or no native stack exists", () => {
		const prs = [pr(2), pr(1), reference(3)];
		expect(groupTaskPRs(prs, [{ sourceKey: prDisplayKey(prs[0]), data: {}, dataUpdatedAt: 1 }]).others).toEqual(prs);
	});
});

describe("task stack presentation", () => {
	const prs = [pr(4), pr(3), pr(2, { state: "merged" })];
	it("shows numbered merge order, all merged layers, and separate other PRs", () => {
		render(<TaskPRStacks groups={groupTaskPRs(prs, [read(stack([prs[2], prs[1]]))])} />);
		const layers = within(screen.getByRole("list", { name: "Stack #7 merge order" })).getAllByRole("listitem");
		expect(layers.map((layer) => layer.textContent)).toEqual(["1#2Change 2", "2#3Change 3"]);
		expect(screen.getByText("Merge order → main")).toBeVisible();
		expect(screen.getByRole("link", { name: "acme/repo #2 Change 2, merged" })).toBeVisible();
		expect(within(screen.getByRole("list", { name: "Other pull requests" })).getByRole("link")).toHaveAttribute("href", pr(4).url);
	});
	it("focuses only tracked task PRs, linking other layers externally", () => {
		const onFocus = vi.fn();
		const groups = groupTaskPRs([pr(3), reference(2)], [read(stack([pr(1), pr(2), pr(3)]))]);
		render(<TaskPRStacks focused={pr(3)} onFocus={onFocus} groups={groups} />);
		fireEvent.click(screen.getByRole("button", { name: "acme/repo #3 Change 3, open", pressed: true }));
		expect(onFocus).toHaveBeenCalledWith(pr(3));
		expect(screen.getByRole("link", { name: "acme/repo #2 Change 2, open" })).toHaveAttribute("href", pr(2).url);
		expect(screen.getByRole("link", { name: "acme/repo #1 Change 1, open" })).toHaveAttribute("href", pr(1).url);
		expect(screen.getByText("Not linked to this task")).toBeVisible();
	});
	it("keeps compact links in order and stops board card clicks", () => {
		const openTask = vi.fn();
		render(<div onClick={openTask}><TaskPRStacks compact groups={groupTaskPRs(prs, [read(stack([prs[2], prs[1]]))])} /></div>);
		const links = within(screen.getByRole("list", { name: "Stack #7 merge order" })).getAllByRole("link");
		expect(links.map((link) => link.getAttribute("href"))).toEqual([pr(2).url, pr(3).url]);
		fireEvent.click(links[0]);
		expect(openTask).not.toHaveBeenCalled();
	});
	it.each([false, true])("normalizes tracked browser links and retains reference URLs (compact=%s)", (compact) => {
		const stacked = pr(1, { url: "https://api.github.com/repos/acme/repo/pulls/1", htmlUrl: pr(1).url });
		const raw = pr(8, { url: "https://api.github.com/repos/acme/repo/pulls/8", htmlUrl: pr(8).url, repo: "" });
		const ref = { ...reference(9), url: `${pr(9).url}?tab=files#discussion` };
		const alias = { ...reference(8), url: raw.url };
		const linked = compact ? [alias, stacked, raw, ref] : [stacked, raw, alias, ref];
		render(<TaskPRStacks compact={compact} groups={groupTaskPRs(linked, [read(stack([pr(1)]))])} />);
		expect(screen.getByRole("link", { name: "acme/repo #1 Change 1, open" })).toHaveAttribute("href", stacked.htmlUrl);
		const others = within(screen.getByRole("list", { name: "Other pull requests" }));
		expect(others.getAllByRole("link")).toHaveLength(2);
		expect(others.getByRole("link", { name: "acme/repo #8 Change 8, open" })).toHaveAttribute("href", raw.htmlUrl);
		expect(others.getByRole("link", { name: "acme/repo #9" })).toHaveAttribute("href", ref.url);
	});
	it("preserves unresolved-comment links and reviewer faces for stacked and standalone PRs", () => {
		const commented = (number: number, reviewerId: string, count: number) => pr(number, { review: { decision: "changes_requested", hasUnresolvedHumanComments: true, unresolvedBy: [{ reviewerId, count, links: [], isBot: false }] } });
		const stacked = commented(1, "ada", 2), other = commented(9, "lin", 3);
		const openTask = vi.fn();
		render(<div onClick={openTask}><TaskPRStacks compact groups={groupTaskPRs([stacked, pr(2), other], [read(stack([stacked, pr(2)]))])} /></div>);
		const layers = within(screen.getByRole("list", { name: "Stack #7 merge order" }));
		const others = within(screen.getByRole("list", { name: "Other pull requests" }));
		const stackedComments = layers.getByRole("link", { name: "Comments on PR #1: 2" });
		expect(stackedComments).toHaveAttribute("href", stacked.url);
		expect(within(stackedComments).getByTitle("ada")).toHaveTextContent("A");
		expect(stackedComments.querySelector("img")).toHaveAttribute("src", expect.stringContaining("ada"));
		const otherComments = others.getByRole("link", { name: "Comments on PR #9: 3" });
		expect(otherComments).toHaveAttribute("href", other.url);
		expect(within(otherComments).getByTitle("lin")).toHaveTextContent("L");
		fireEvent.click(otherComments);
		expect(openTask).not.toHaveBeenCalled();
	});
	it("uses current tracked state while retaining cached layer order", () => {
		const current = pr(1, { state: "merged" });
		render(<TaskPRStacks compact groups={groupTaskPRs([current], [read(stack([pr(1), pr(2)]))])} />);
		expect(screen.getByRole("link", { name: "acme/repo #1 Change 1, merged" })).toBeVisible();
	});
	it("localizes stack labels and accessible comment counts", async () => {
		await appI18n.changeLanguage("de");
		try {
			const other = pr(9, { review: { decision: "none", hasUnresolvedHumanComments: true, unresolvedBy: [{ reviewerId: "ada", count: 3, links: [], isBot: false }] } });
			render(<TaskPRStacks compact groups={groupTaskPRs([pr(1), other], [read(stack([pr(1), pr(2)]))])} />);
			expect(screen.getByRole("list", { name: "Merge-Reihenfolge von Stack #7" })).toBeVisible();
			expect(screen.getByText("Andere PRs")).toBeVisible();
			expect(screen.getByRole("link", { name: "Kommentare zu PR #9: 3" })).toBeVisible();
		} finally { await appI18n.changeLanguage("en"); }
	});
});

describe("host-scoped stack reads", () => {
	let client: QueryClient;
	beforeEach(() => {
		vi.stubEnv("VITE_AO_THIN_CLIENT", "1");
		mocks.get.mockReset().mockResolvedValue({ data: {} });
		mocks.host.mockClear();
		client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
	});
	afterEach(() => { client.clear(); focusManager.setFocused(undefined); vi.useRealTimers(); vi.restoreAllMocks(); vi.unstubAllEnvs(); });
	const wrapper = ({ children }: { children: React.ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
	it("uses the remote API and shares the existing per-PR cache", async () => {
		mocks.get.mockResolvedValue({ data: { stack: stack([pr(1), pr(2)]) } });
		renderHook(() => useTaskPRStacks([pr(1)], "asb"), { wrapper });
		await waitFor(() => expect(client.getQueryData(prStackQueryKey(pr(1).url, "asb"))).toEqual({ stack: stack([pr(1), pr(2)]) }));
		expect(mocks.host).toHaveBeenCalledWith("asb");
		expect(mocks.get).toHaveBeenCalledWith("/api/v1/prs/{id}/stack", expect.objectContaining({ params: { path: { id: "1" }, query: { prUrl: pr(1).url } }, signal: expect.any(AbortSignal) }));
	});
	it.each([{ hostId: undefined, enabled: true }, { hostId: "asb", enabled: false }])("never reads for an unscoped or disabled view (%j)", ({ hostId, enabled }) => {
		renderHook(() => useTaskPRStacks([pr(1)], hostId, enabled), { wrapper });
		expect(mocks.get).not.toHaveBeenCalled();
	});
	it("does not read references or GitLab PRs, and deduplicates tracked PRs", async () => {
		renderHook(() => useTaskPRStacks([pr(1), reference(1), reference(2), pr(3, { provider: "gitlab" })], "asb"), { wrapper });
		await waitFor(() => expect(mocks.get).toHaveBeenCalledTimes(1));
	});
	it("does not request stacks in the full desktop", () => {
		vi.stubEnv("VITE_AO_THIN_CLIENT", "0");
		renderHook(() => useTaskPRStacks([pr(1)], "asb"), { wrapper });
		expect(mocks.get).not.toHaveBeenCalled();
	});
	it("keeps the last known order and reports incomplete stack data on refresh failure", async () => {
		client.setQueryData(prStackQueryKey(pr(1).url, "asb"), { stack: stack([pr(1), pr(2)]) }, { updatedAt: Date.now() - 120_000 });
		mocks.get.mockRejectedValue(new Error("offline"));
		const { result } = renderHook(() => useTaskPRStacks([pr(2), pr(1), pr(3)], "asb"), { wrapper });
		await waitFor(() => expect(result.current.unavailable).toBe(true));
		expect(result.current.stacks[0].layers.map((pr) => pr.number)).toEqual([1, 2]);
		expect(result.current.others.map((pr) => pr.number)).toEqual([3]);
	});
	it("reads each complete stack once for multiple tracked layers, sharing the PR cache", async () => {
		mocks.get.mockImplementation(async (_path, options) => ({ data: options.params.path.id === "9" ? {} : { stack: stack([pr(1), pr(2), pr(3)]) } }));
		const { result } = renderHook(() => useTaskPRStacks([pr(3), pr(2), pr(1), pr(9)], "asb"), { wrapper });
		await waitFor(() => expect(result.current.stacks).toHaveLength(1));
		expect(mocks.get.mock.calls.map(([, options]) => options.params.path.id)).toEqual(["1", "9"]);
		for (const number of [1, 2, 3]) expect(client.getQueryData(prStackQueryKey(pr(number).url, "asb"))).toEqual({ stack: stack([pr(1), pr(2), pr(3)]) });
		const firstObserved = client.getQueryState(prStackQueryKey(pr(1).url, "asb"))?.dataUpdatedAt;
		expect(client.getQueryState(prStackQueryKey(pr(2).url, "asb"))?.dataUpdatedAt).toBe(firstObserved);
	});
	it("selects the newest member snapshot before covering and sharing a stack", async () => {
		const now = Date.now();
		const older = { stack: stack([pr(1), pr(2)]) }, newer = { stack: stack([pr(2), pr(1)]) };
		const firstKey = prStackQueryKey(pr(1).url, "asb"), secondKey = prStackQueryKey(pr(2).url, "asb");
		client.setQueryData(firstKey, older, { updatedAt: now - 30_000 });
		client.setQueryData(secondKey, newer, { updatedAt: now });
		const memberBefore = client.getQueryState(secondKey);
		const { result } = renderHook(() => useTaskPRStacks([pr(1), pr(2)], "asb"), { wrapper });
		await waitFor(() => expect(result.current.stacks).toHaveLength(1));
		expect(result.current.ordered.map((item) => item.number)).toEqual([2, 1]);
		expect(result.current.stacks).toEqual([newer.stack]);
		expect(client.getQueryData(firstKey)).toEqual(newer);
		expect(client.getQueryState(firstKey)?.dataUpdatedAt).toBe(now);
		expect(client.getQueryState(secondKey)).toBe(memberBefore);
		expect(client.getQueryData(secondKey)).toEqual(newer);
		expect(mocks.get).not.toHaveBeenCalled();
	});
	it("preserves and processes a newer member observation from another stack", async () => {
		const now = Date.now();
		const older = { stack: stack([pr(1), pr(2)]) };
		const newer = { stack: stack([pr(2), pr(3)], { url: "https://github.com/acme/repo/stack/8", number: 8 }) };
		client.setQueryData(prStackQueryKey(pr(1).url, "asb"), older, { updatedAt: now - 30_000 });
		const memberKey = prStackQueryKey(pr(2).url, "asb");
		client.setQueryData(memberKey, newer, { updatedAt: now });
		const memberBefore = client.getQueryState(memberKey);
		const { result } = renderHook(() => useTaskPRStacks([pr(1), pr(2), pr(3)], "asb"), { wrapper });
		await waitFor(() => expect(result.current.stacks).toHaveLength(2));
		expect(result.current.stacks.map((item) => item.url)).toEqual([older.stack.url, newer.stack.url]);
		expect(result.current.stacks[0].layers.map((layer) => layer.number)).toEqual([1]);
		expect(client.getQueryState(memberKey)).toBe(memberBefore);
		expect(client.getQueryData(prStackQueryKey(pr(3).url, "asb"))).toEqual(newer);
		expect(client.getQueryState(prStackQueryKey(pr(3).url, "asb"))?.dataUpdatedAt).toBe(now);
		expect(mocks.get).not.toHaveBeenCalled();
	});
	it.each([false, true])("honors a fresh no-stack member without overwriting its newer action cache (API URL=%s)", async (apiURL) => {
		const now = Date.now(), known = stack([pr(99, { state: "merged" }), pr(1), pr(2), pr(3)]);
		const member = pr(2, apiURL ? { url: "https://api.github.com/repos/acme/repo/pulls/2", htmlUrl: pr(2).url } : {});
		client.setQueryData(prStackQueryKey(pr(1).url, "asb"), { stack: known }, { updatedAt: now - 30_000 });
		const memberKey = prStackQueryKey(member.url, "asb");
		client.setQueryData(memberKey, {}, { updatedAt: now });
		const memberBefore = client.getQueryState(memberKey);
		const { result } = renderHook(() => useTaskPRStacks([pr(1), member, pr(3)], "asb"), { wrapper });
		await waitFor(() => expect(result.current.others).toEqual([member]));
		expect(result.current.stacks[0].layers.map((layer) => layer.number)).toEqual([99, 1, 3]);
		expect(client.getQueryState(memberKey)).toBe(memberBefore);
		expect(client.getQueryData(memberKey)).toEqual({});
		expect(client.getQueryState(memberKey)?.dataUpdatedAt).toBe(now);
		expect(mocks.get).not.toHaveBeenCalled();
	});
	it("bounds board refreshes to five minutes and performs one read per stack on refresh", async () => {
		vi.useFakeTimers();
		mocks.get.mockResolvedValue({ data: { stack: stack([pr(1), pr(2), pr(3)]) } });
		renderHook(() => useTaskPRStacks([pr(1), pr(2), pr(3)], "asb", true, BOARD_STACK_REFRESH_MS), { wrapper });
		await act(async () => { await vi.advanceTimersByTimeAsync(1); });
		expect(mocks.get).toHaveBeenCalledTimes(1);
		await act(async () => { await vi.advanceTimersByTimeAsync(BOARD_STACK_REFRESH_MS - 2); });
		expect(mocks.get).toHaveBeenCalledTimes(1);
		await act(async () => { await vi.advanceTimersByTimeAsync(2); });
		expect(mocks.get).toHaveBeenCalledTimes(2);
		expect(mocks.get.mock.calls.map(([, options]) => options.params.path.id)).toEqual(["1", "1"]);
	});
	it("does not retry every layer when refreshing a known stack fails", async () => {
		client.setQueryData(prStackQueryKey(pr(1).url, "asb"), { stack: stack([pr(1), pr(2), pr(3)]) }, { updatedAt: Date.now() - 120_000 });
		mocks.get.mockRejectedValue(new Error("offline"));
		const { result } = renderHook(() => useTaskPRStacks([pr(1), pr(2), pr(3)], "asb"), { wrapper });
		await waitFor(() => expect(result.current.unavailable).toBe(true));
		expect(mocks.get).toHaveBeenCalledTimes(1);
		expect(result.current.stacks).toHaveLength(1);
	});
	it("retains the task snapshot after default cache collection and a failed background refresh", async () => {
		vi.useFakeTimers();
		const prs = [pr(1), pr(2), pr(3), pr(9)];
		const known = stack([pr(99, { state: "merged" }), ...prs.slice(0, 3)]);
		mocks.get.mockImplementation(async (_path, options) => ({ data: options.params.path.id === "9" ? {} : { stack: known } }));
		const { result } = renderHook(() => useTaskPRStacks(prs, "asb", true, BOARD_STACK_REFRESH_MS), { wrapper });
		await act(async () => { await vi.advanceTimersByTimeAsync(1); });
		expect(result.current.stacks).toEqual([known]);
		expect(mocks.get).toHaveBeenCalledTimes(2);
		const taskKey = ["task-pr-stacks", "asb", ...prs.map(prDisplayKey)];
		const observed = client.getQueryData<{ reads: unknown[] }>(taskKey)?.reads[0];
		expect(observed).toBeDefined();
		await act(async () => {
			focusManager.setFocused(false);
			await vi.advanceTimersByTimeAsync(BOARD_STACK_REFRESH_MS + 1);
		});
		for (const item of prs) expect(client.getQueryState(prStackQueryKey(item.url, "asb"))).toBeUndefined();
		expect(mocks.get).toHaveBeenCalledTimes(2);
		mocks.get.mockRejectedValue(new Error("offline"));
		await act(async () => {
			focusManager.setFocused(true);
			await vi.advanceTimersByTimeAsync(1);
		});
		expect(result.current.unavailable).toBe(true);
		expect(result.current.stacks).toEqual([known]);
		expect(result.current.ordered.map((item) => item.number)).toEqual([1, 2, 3, 9]);
		expect(result.current.others.map((item) => item.number)).toEqual([9]);
		expect(result.current.linked.has(prDisplayKey(pr(99)))).toBe(false);
		expect(client.getQueryData<{ reads: unknown[] }>(taskKey)?.reads[0]).toEqual(observed);
		expect(mocks.get.mock.calls.map(([, options]) => options.params.path.id)).toEqual(["1", "9", "1", "9"]);
		const recovered = stack([pr(99, { state: "merged" }), pr(3), pr(1), pr(2)]);
		mocks.get.mockImplementation(async (_path, options) => ({ data: options.params.path.id === "9" ? {} : { stack: recovered } }));
		await act(async () => {
			focusManager.setFocused(false);
			await vi.advanceTimersByTimeAsync(BOARD_STACK_REFRESH_MS + 1);
			focusManager.setFocused(true);
			await vi.advanceTimersByTimeAsync(1);
		});
		expect(result.current.unavailable).toBe(false);
		expect(result.current.stacks).toEqual([recovered]);
		expect(result.current.ordered.map((item) => item.number)).toEqual([3, 1, 2, 9]);
		expect(mocks.get.mock.calls.map(([, options]) => options.params.path.id)).toEqual(["1", "9", "1", "9", "1", "9"]);
	});
	it("retains newer no-stack observations through default GC and failure, then accepts rejoining", async () => {
		vi.useFakeTimers();
		const prs = [pr(1), pr(2), pr(3)], now = Date.now();
		const known = stack([pr(99, { state: "merged" }), ...prs]);
		client.setQueryData(prStackQueryKey(pr(1).url, "asb"), { stack: known }, { updatedAt: now - 30_000 });
		client.setQueryData(prStackQueryKey(pr(2).url, "asb"), {}, { updatedAt: now });
		const taskKey = ["task-pr-stacks", "asb", ...prs.map(prDisplayKey)];
		const { result } = renderHook(() => useTaskPRStacks(prs, "asb", true, BOARD_STACK_REFRESH_MS), { wrapper });
		await act(async () => { await vi.advanceTimersByTimeAsync(1); });
		expect(result.current.others).toEqual([pr(2)]);
		expect(result.current.stacks[0].layers.map((layer) => layer.number)).toEqual([99, 1, 3]);
		const observations = client.getQueryData<{ reads: { sourceKey: string; dataUpdatedAt: number }[] }>(taskKey)?.reads;
		const empty = observations?.find((read) => read.sourceKey === prDisplayKey(pr(2)));
		expect(empty?.dataUpdatedAt).toBe(now);
		expect(mocks.get).not.toHaveBeenCalled();
		await act(async () => {
			focusManager.setFocused(false);
			await vi.advanceTimersByTimeAsync(BOARD_STACK_REFRESH_MS + 1);
		});
		for (const item of prs) expect(client.getQueryState(prStackQueryKey(item.url, "asb"))).toBeUndefined();
		mocks.get.mockRejectedValue(new Error("offline"));
		await act(async () => {
			focusManager.setFocused(true);
			await vi.advanceTimersByTimeAsync(1);
		});
		expect(result.current.unavailable).toBe(true);
		expect(result.current.others).toEqual([pr(2)]);
		expect(result.current.stacks[0].layers.map((layer) => layer.number)).toEqual([99, 1, 3]);
		expect(client.getQueryData<{ reads: unknown[] }>(taskKey)?.reads).toEqual(observations);
		expect(mocks.get.mock.calls.map(([, options]) => options.params.path.id)).toEqual(["1", "2"]);
		const recovered = stack([pr(99, { state: "merged" }), pr(3), pr(2), pr(1)]);
		mocks.get.mockResolvedValue({ data: { stack: recovered } });
		await act(async () => {
			await client.invalidateQueries({ queryKey: taskKey });
			await vi.advanceTimersByTimeAsync(1);
		});
		expect(result.current.unavailable).toBe(false);
		expect(result.current.stacks).toEqual([recovered]);
		expect(result.current.others).toEqual([]);
		expect(client.getQueryData(prStackQueryKey(pr(2).url, "asb"))).toEqual({ stack: recovered });
		expect(mocks.get.mock.calls.map(([, options]) => options.params.path.id)).toEqual(["1", "2", "1"]);
	});
	it("stops the sequential pipeline after unmount without cancelling a shared PR read", async () => {
		let finish!: (value: { data: object }) => void;
		mocks.get.mockImplementation(() => new Promise((resolve) => { finish = resolve; }));
		const { unmount } = renderHook(() => useTaskPRStacks([pr(1), pr(9)], "asb"), { wrapper });
		await waitFor(() => expect(mocks.get).toHaveBeenCalledTimes(1));
		unmount();
		await act(async () => { finish({ data: {} }); });
		expect(mocks.get).toHaveBeenCalledTimes(1);
		expect(mocks.get.mock.calls[0][1].signal.aborted).toBe(false);
		expect(client.getQueryData(prStackQueryKey(pr(1).url, "asb"))).toEqual({});
	});
});
