vi.mock("../hooks/useHostConnection", () => ({
  useConnectedHosts: () => ["host-a", "host-b"],
}));
import { useState } from "react";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { TaskCostLimitField, TaskCostLimitBadge } from "./TaskCostLimit";

describe("TaskCostLimitField", () => {
  it("defaults to unlimited and accepts a dollar-prefixed whole amount", async () => {
    const changed = vi.fn();
    const valid = vi.fn();
    function Form() {
      const [value, setValue] = useState<number | null>(null);
      return (
        <TaskCostLimitField
          value={value}
          onChange={(v) => {
            setValue(v);
            changed(v);
          }}
          onValidityChange={valid}
        />
      );
    }
    render(<Form />);
    const user = userEvent.setup();
    expect(screen.getByRole("checkbox", { name: "Unlimited" })).toBeChecked();
    expect(screen.getByLabelText("Maximum task cost (USD)")).toBeDisabled();
    await user.click(screen.getByRole("checkbox", { name: "Unlimited" }));
    const field = screen.getByLabelText("Maximum task cost (USD)");
    await user.clear(field);
    await user.type(field, "$25");
    expect(changed).toHaveBeenLastCalledWith(25);
    expect(valid).toHaveBeenLastCalledWith(true);
    await user.click(screen.getByRole("checkbox", { name: "Unlimited" }));
    expect(changed).toHaveBeenLastCalledWith(null);
  });
  it("rejects empty, decimal, negative and excessive values without changing the saved amount", async () => {
    const changed = vi.fn();
    const valid = vi.fn();
    render(
      <TaskCostLimitField
        value={10}
        onChange={changed}
        onValidityChange={valid}
      />,
    );
    const user = userEvent.setup();
    const field = screen.getByLabelText("Maximum task cost (USD)");
    for (const input of ["", "-1", "1.5", "1000000001"]) {
      await user.clear(field);
      if (input) await user.type(field, input);
      expect(field).toHaveAttribute("aria-invalid", "true");
      expect(valid).toHaveBeenLastCalledWith(false);
    }
  });
});

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), host: vi.fn() }));
vi.mock("../lib/host-clients", () => ({
  clientForSessionHost: (host: string) => {
    api.host(host);
    return { GET: api.get, PUT: api.put };
  },
}));
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { HarnessCostSetting, TaskCostLimitEditor } from "./TaskCostLimit";
import { waitFor } from "@testing-library/react";

it("defaults harness counting to yes and persists the selected host's opt-out", async () => {
  api.get.mockResolvedValue({ data: { harnesses: [] } });
  api.put.mockResolvedValue({
    data: { harnesses: [{ harness: "codex", countsTowardsLimit: false }] },
  });
  const cache = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    <QueryClientProvider client={cache}>
      <HarnessCostSetting harness="codex" hostId="host-b" />
    </QueryClientProvider>,
  );
  const checkbox = screen.getByRole("checkbox", {
    name: "Count reported costs towards task limits",
  });
  await waitFor(() => expect(checkbox).toBeEnabled());
  expect(checkbox).toBeChecked();
  await userEvent.setup().click(checkbox);
  await waitFor(() => expect(checkbox).not.toBeChecked());
  expect(api.host).toHaveBeenLastCalledWith("host-b");
  expect(api.put).toHaveBeenLastCalledWith("/api/v1/settings/harness-costs", {
    body: { harness: "codex", countsTowardsLimit: false },
  });
});

it("edits the shared task budget from an agent's inspector and removes it explicitly", async () => {
  api.get.mockResolvedValue({
    data: {
      taskId: "lead",
      maxCostUsd: 5,
      reportedCostUsd: 6,
      reached: true,
      stopPending: false,
      revision: 2,
    },
  });
  api.put.mockResolvedValue({
    data: {
      taskId: "lead",
      maxCostUsd: null,
      reportedCostUsd: 6,
      reached: false,
      stopPending: false,
      revision: 3,
    },
  });
  const cache = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    <QueryClientProvider client={cache}>
      <TaskCostLimitEditor sessionId="child" hostId="host-a" />
    </QueryClientProvider>,
  );
  await screen.findByText(/Cost limit reached\. Raise/);
  await userEvent
    .setup()
    .click(screen.getByRole("checkbox", { name: "Unlimited" }));
  await userEvent
    .setup()
    .click(screen.getByRole("button", { name: "Save cost limit" }));
  await waitFor(() =>
    expect(api.put).toHaveBeenLastCalledWith(
      "/api/v1/sessions/{sessionId}/cost-limit",
      { params: { path: { sessionId: "lead" } }, body: { maxCostUsd: null } },
    ),
  );
  expect(api.host).toHaveBeenLastCalledWith("host-a");
});

it("shows the board's host-qualified limit and updates from inspector cache changes", async () => {
  api.get.mockResolvedValue({
    data: { taskId: "lead", maxCostUsd: 0, reportedCostUsd: 0 },
  });
  const cache = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    <QueryClientProvider client={cache}>
      <TaskCostLimitBadge hostId="host-b" sessionId="lead" />
    </QueryClientProvider>,
  );
  expect(await screen.findByText("$0")).toBeVisible();
  expect(api.host).toHaveBeenCalledWith("host-b");
  expect(api.get).toHaveBeenCalledWith(
    "/api/v1/sessions/{sessionId}/cost-limit",
    { params: { path: { sessionId: "lead" } } },
  );
  cache.setQueryData(["task-cost-limit", "host-b", "lead"], {
    taskId: "lead",
    maxCostUsd: null,
    reportedCostUsd: 0,
  });
  expect(await screen.findByText("Unlimited")).toBeVisible();
});
