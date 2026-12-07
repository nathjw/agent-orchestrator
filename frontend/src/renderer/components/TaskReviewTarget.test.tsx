import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, expect, it, vi } from "vitest";
import { ReviewTargetDetails, TaskReviewTarget } from "./TaskReviewTarget";
import type { components } from "../../api/schema";
const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), host: vi.fn() }));
vi.mock("../hooks/useHostConnection", () => ({ useConnectedHosts: () => ["host-a"] }));
vi.mock("../lib/host-clients", () => ({ clientForSessionHost: (host: string) => { api.host(host); return { GET: api.get, POST: api.post }; } }));
const task: components["schemas"]["DomainTaskWorkflow"] = {
 taskId: "reviewer", lifecycle: "open", epoch: 1, revision: 2, outputReady: false, reviewAutoArchiveOnMerge: true, updatedAt: "2026-12-07T00:00:00Z",
 reviewTarget: { taskId: "reviewer", projectId: "p", prUrl: "https://github.com/o/r/pull/1", provider: "github", host: "github.com", repo: "o/r", number: 1, title: "A change", headSha: "sha2", reviewPartial: false, observationUnavailable: false, updatedAt: "2026-12-07T00:00:00Z" },
 reviewRequests: [{ id: "attempt", taskId: "reviewer", requestId: "first", targetSha: "sha1", status: "completed", publish: false, createdAt: "2026-12-07T00:00:00Z" }],
};
beforeEach(() => vi.clearAllMocks());
it("distinguishes a completed review target from owned PRs and new-head coverage", () => {
 render(<ReviewTargetDetails task={task} compact />);
 expect(screen.getByText("Review target · Review only")).toBeVisible();
 expect(screen.getByText("Review completed")).toBeVisible();
 expect(screen.getByText(/New commits since review/)).toBeVisible();
 expect(screen.getByText("Reviewed head: sha1")).toBeVisible();
});
it.each(["failed", "cancelled", "pending", "running"] as const)("does not show %s as completed", status => {
 render(<ReviewTargetDetails task={{ ...task, reviewRequests: [{ ...task.reviewRequests![0], status }] }} />);
 expect(screen.getByText(`Review ${status}`)).toBeVisible();
 expect(screen.queryByText("Review completed")).toBeNull();
});
it("requests a later review only on explicit input and uses the selected host", async () => {
 api.get.mockResolvedValue({ data: { task } }); api.post.mockResolvedValue({ data: {} });
 const cache = new QueryClient({ defaultOptions: { queries: { retry: false } } });
 render(<QueryClientProvider client={cache}><TaskReviewTarget sessionId="reviewer" hostId="host-a" /></QueryClientProvider>);
 await screen.findByText("Review completed"); expect(api.post).not.toHaveBeenCalled();
 await userEvent.setup().click(screen.getByRole("button", { name: "Request another review" }));
 await waitFor(() => expect(api.post).toHaveBeenCalledWith("/api/v1/sessions/{sessionId}/reviews/trigger", { params: { path: { sessionId: "reviewer" } }, body: { requestId: expect.any(String), prUrl: task.reviewTarget!.prUrl, publish: true } }));
 expect(api.host).toHaveBeenLastCalledWith("host-a");
});
it("offers no new attempt on archived tasks", async () => {
 api.get.mockResolvedValue({ data: { task: { ...task, lifecycle: "archived" } } });
 const cache = new QueryClient({ defaultOptions: { queries: { retry: false } } });
 render(<QueryClientProvider client={cache}><TaskReviewTarget sessionId="reviewer" hostId="host-a" /></QueryClientProvider>);
 await screen.findByText("Review completed");
 expect(screen.queryByRole("button", { name: "Request another review" })).toBeNull();
 expect(api.post).not.toHaveBeenCalled();
});

it("uses the rich PR card with verified metadata and review-specific status", () => {
 render(<ReviewTargetDetails task={{...task,reviewTarget:{...task.reviewTarget!,state:"draft",author:"review-author",sourceBranch:"feature/independent",targetBranch:"main",changedFiles:4,additions:42,deletions:7}}} />);
 expect(screen.getByText("A change")).toBeVisible();
 expect(screen.getByText("draft")).toBeVisible();
 expect(screen.getByText(/feature\/independent/)).toBeVisible();
 expect(screen.getByText("review-author")).toBeVisible();
 expect(screen.getByText("4 files")).toBeVisible();
 expect(screen.getByText("+42")).toBeVisible();
 expect(screen.getByText("-7")).toBeVisible();
 expect(screen.getByText(/does not mean approval or merge readiness/)).toBeVisible();
});

it("keeps closed-without-merge distinct on the board", () => {
 render(<ReviewTargetDetails compact task={{...task,reviewTarget:{...task.reviewTarget!,state:"closed"}}} />);
 expect(screen.getByText("closed")).toBeVisible();
 expect(screen.getByText("Review completed")).toBeVisible();
 expect(api.post).not.toHaveBeenCalled();
});

it("shows failing checks and changes requested as review evidence, with the published result", () => {
 const result = {id:"attempt",reviewId:"review",sessionId:"reviewer",prUrl:task.reviewTarget!.prUrl,targetSha:"sha1",status:"complete",verdict:"changes_requested",body:"A race needs attention",githubReviewId:"42",harness:"codex",autoInjectReview:false,batchId:"batch",createdAt:task.updatedAt,triggerSource:"manual" as const};
 render(<ReviewTargetDetails task={{...task,reviewTarget:{...task.reviewTarget!,state:"open",ci:"failing",ciObservedAt:task.updatedAt,review:"changes_requested",reviewObservedAt:task.updatedAt,observationUnavailable:true},reviewRequests:[{...task.reviewRequests![0],publish:true,result}]}} />);
 expect(screen.getByText("Review completed · Changes requested")).toBeVisible();
 expect(screen.getByText(/CI: failing · Provider review: changes requested/)).toBeVisible();
 expect(screen.getByText(/Provider observation unavailable/)).toBeVisible();
 expect(screen.getByText("Current head: sha2")).toBeVisible();
 expect(screen.getByRole("link",{name:"Published review"})).toHaveAttribute("href","https://github.com/o/r/pull/1#pullrequestreview-42");
 expect(api.post).not.toHaveBeenCalled();
});

it.each(["merged","closed"] as const)("retains %s evidence without offering another review", async state => {
 api.get.mockResolvedValue({data:{task:{...task,reviewTarget:{...task.reviewTarget!,state}}}});
 const cache=new QueryClient({defaultOptions:{queries:{retry:false}}});
 render(<QueryClientProvider client={cache}><TaskReviewTarget hostId="host-a" sessionId="reviewer"/></QueryClientProvider>);
 await screen.findByText("Review completed");
 expect(screen.queryByRole("button",{name:"Request another review"})).toBeNull();
 expect(api.post).not.toHaveBeenCalled();
});
