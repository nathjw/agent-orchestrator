import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { TaskGroupEditor, TaskGroupPicker, canGroup } from "./TaskGroups";
import { groupCostsQuery, TaskGroupSpend } from "./TaskGroupSpend";
import type { WorkspaceSession } from "../types/workspace";

const api = vi.hoisted(() => ({ GET: vi.fn(), PUT: vi.fn(), POST: vi.fn(), DELETE: vi.fn(), revision: 1, host: vi.fn() }));
vi.mock("../lib/host-clients", () => ({
  connectionRevisionForHost: () => api.revision,
  clientForSessionHost: (id: string) => {
    api.host(id);
    return api;
  },
}));
vi.mock("../hooks/useHostConnection", () => ({ useConnectedHosts: () => ["alpha"] }));
vi.mock("../hooks/useWorkspaceQuery", () => ({ workspaceQueryKeyForHost: (id: string) => ["remote-workspaces", id] }));

const group = { id: "one", projectId: "p", name: "Launch", revision: 4 };
const root = { id: "lead", workspaceId: "p", hostId: "alpha", taskGroupRevision: 2 } as WorkspaceSession;
const props = { hostId: "alpha", projectId: "p" };
beforeEach(() => {
  vi.resetAllMocks();
  api.revision = 1;
  api.GET.mockResolvedValue({ data: { groups: [group] } });
});
afterEach(cleanup);

it("cancels without changes and retries a lost create response using the same identity", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  api.POST.mockRejectedValueOnce(new Error("Connection lost")).mockResolvedValueOnce({ data: group });
  render(
    <QueryClientProvider client={new QueryClient()}>
      <TaskGroupPicker {...props} onChange={onChange} />
    </QueryClientProvider>,
  );
  await user.click(await screen.findByRole("button", { name: "Create group" }));
  await user.keyboard("Ignore{Escape}");
  expect(onChange).not.toHaveBeenCalled();
  expect(api.POST).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "Create group" }));
  await user.keyboard("  Launch  {Enter}");
  expect(await screen.findByRole("alert")).toHaveTextContent("Connection lost");
  await user.click(screen.getByRole("button", { name: "Create group" }));
  await waitFor(() => expect(onChange).toHaveBeenCalledWith({ id: "one", revision: 4 }));
  expect(api.POST.mock.calls[0]).toEqual(api.POST.mock.calls[1]);
  expect(api.POST.mock.calls[0][1].body).toEqual({ name: "Launch", clientRequestId: expect.any(String) });
});

it("uses the revision seen when rename started and does not carry drafts to another host", async () => {
  const user = userEvent.setup();
  const cache = new QueryClient();
  const change = vi.fn();
  const view = (hostId: string) => (
    <QueryClientProvider client={cache}>
      <TaskGroupPicker {...props} hostId={hostId} savedId="one" onChange={change} />
    </QueryClientProvider>
  );
  const { rerender } = render(view("alpha"));
  await user.click(await screen.findByRole("button", { name: "Rename group" }));
  api.PUT.mockResolvedValue({ error: {}, response: { status: 409 } });
  api.GET.mockResolvedValue({ data: { groups: [{ ...group, revision: 5 }] } });
  await cache.invalidateQueries();
  await user.keyboard(" updated{Enter}");
  expect(await screen.findByRole("alert")).toHaveTextContent("Check for changes");
  expect(api.PUT.mock.calls[0][1].body).toMatchObject({ revision: 4, name: "Launch updated" });
  api.GET.mockResolvedValue({ data: { groups: [{ ...group, name: "Elsewhere" }] } });
  rerender(view("beta"));
  await screen.findByRole("option", { name: "Elsewhere" });
  expect(screen.queryByRole("textbox")).toBeNull();
  expect(api.host).toHaveBeenLastCalledWith("beta");
  expect(change).not.toHaveBeenCalled();
});

it("fences inspector moves and clear on the selected root and exposes conflicts", async () => {
  const user = userEvent.setup();
  const cache = new QueryClient();
  api.PUT.mockResolvedValueOnce({ data: { ok: true } }).mockResolvedValueOnce({ error: {}, response: { status: 409 } });
  const view = (session: WorkspaceSession) => (
    <QueryClientProvider client={cache}>
      <TaskGroupEditor session={session} />
    </QueryClientProvider>
  );
  const { rerender } = render(view(root));
  await screen.findByRole("combobox", { name: "Task group" });
  api.GET.mockResolvedValueOnce({ data: { taskUsd: 20, projectedUsd: 50, wouldHold: true } });
  await user.selectOptions(screen.getByRole("combobox"), "one");
  expect(await screen.findByRole("alert")).toHaveTextContent("all teams");
  expect(screen.getByText(/Task history/)).toHaveTextContent("$20.00 · Group after move $50.00");
  expect(api.PUT).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "Confirm" }));
  expect(api.PUT).toHaveBeenCalledWith("/api/v1/projects/{projectId}/tasks/{sessionId}/group", {
    params: { path: { projectId: "p", sessionId: "lead" } },
    body: { revision: 2, group: { id: "one", revision: 4 } },
  });
  rerender(view({ ...root, taskGroupId: "one", taskGroupRevision: 3 }));
  await user.selectOptions(screen.getByRole("combobox"), "");
  await screen.findByRole("alert");
  expect(api.PUT.mock.calls[1][1].body).toEqual({ revision: 3, group: { id: "", revision: 0 } });
  expect(screen.getByRole("combobox")).toHaveValue("one");
  for (const other of [
    { taskParentId: "lead" },
    { kind: "orchestrator" as const },
    { workspaceId: "__standalone__" },
  ]) {
    expect(canGroup({ ...root, ...other })).toBe(false);
  }
});

it("offers retry when loading groups fails", async () => {
  api.GET.mockResolvedValue({ error: {}, response: { status: 404 } });
  render(
    <QueryClientProvider client={new QueryClient()}>
      <TaskGroupPicker {...props} onChange={vi.fn()} />
    </QueryClientProvider>,
  );
  expect(await screen.findByRole("button", { name: "Retry loading groups" })).toBeVisible();
  expect(screen.queryByRole("combobox")).toBeNull();
  expect(api.PUT).not.toHaveBeenCalled();
});


it("rejects spend from a previous connection to the same host", async () => {
  const client = new QueryClient();
  const request = groupCostsQuery("alpha", "p", true);
  api.GET.mockResolvedValueOnce({ data: { projectId: "p", groups: [] } });
  const result = client.fetchQuery(request);
  api.revision++;
  await expect(result).rejects.toThrow("Group costs unavailable");
  expect(client.getQueryData(request.queryKey)).toBeUndefined();
  expect(groupCostsQuery("alpha", "p", true).queryKey).not.toEqual(request.queryKey);
  client.clear();
});

it("edits the host group cap, shows shutdown and requires explicit recovery", async () => {
  const user = userEvent.setup();
  const cache = new QueryClient();
  let budget = { revision: 4, maxCostUsd: null as number | null, pendingStops: 0, reached: false, resumeRequired: false };
  api.GET.mockImplementation(async () => ({
    data: { projectId: "p", groups: [{ groupId: "one", taskCount: 0, reportedCostUsd: 0, reportingTaskCount: 0, ...budget }] },
  }));
  api.PUT.mockImplementation(async () => {
    budget = { revision: 6, maxCostUsd: 0, reached: true, pendingStops: 2, resumeRequired: false };
    return { data: { ok: true } };
  });
  api.POST.mockResolvedValue({ data: { ok: true } });
  render(<QueryClientProvider client={cache}><TaskGroupSpend hostId="alpha" group={group} /></QueryClientProvider>);
  await user.click(await screen.findByRole("button", { name: /Group spend · \$0.00/ }));
  await user.click(await screen.findByRole("checkbox", { name: "Unlimited" }));
  const input = screen.getByLabelText("Group limit (USD)");
  await user.clear(input);
  await user.type(input, "1.5");
  const save = screen.getByRole("button", { name: "Save cost limit" });
  expect(save).toBeDisabled();
  await user.clear(input);
  await user.type(input, "0");
  expect(await screen.findByRole("alert")).toHaveTextContent("all teams");
  await user.click(save);
  expect(api.PUT).toHaveBeenCalledWith("/api/v1/projects/{projectId}/task-groups/{groupId}/cost-limit", {
    params: { path: { projectId: "p", groupId: "one" } }, body: { revision: 4, maxCostUsd: 0 },
  });
  await screen.findByText(/Teams still stopping · 2/);
  budget = { revision: 8, maxCostUsd: null, reached: false, pendingStops: 0, resumeRequired: true };
  await cache.invalidateQueries();
  expect(api.POST).not.toHaveBeenCalled();
  await user.click(await screen.findByRole("button", { name: "Allow resumption" }));
  await waitFor(() => expect(api.POST).toHaveBeenCalledWith(expect.stringContaining("/resume"), {
    params: { path: { projectId: "p", groupId: "one" } }, body: { revision: 8 },
  }));
});
