import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it } from "vitest";
import { ActivityRun } from "./ActivityRun";
import { ChatLinkProvider } from "./ChatMarkdown";
import { ActivityRow } from "./ChatTimelineItems";
import { TimelineTimestamp } from "./TimelineTimestamp";
import { ThinkingGroup } from "../../../thin-client/renderer/ThinkingGroup";
import type { ConversationActivity } from "../../types/conversation";

afterEach(cleanup);
const first = "2026-12-08T01:01:00Z";
const second = "2026-12-08T01:02:00Z";
const activity = (id: string, createdAt: string): ConversationActivity => ({
 kind: "activity", id, sequence: Number(id), revision: 0, createdAt,
 activityKind: "command", status: "completed", summary: "List sessions",
 detail: { command: `ao session ls --json | python3 -c 'print(${id})'`, output: `Output ${id}` },
});

it.each([undefined, "", "not-a-time"])("does not fabricate a clock for %s", at => {
 const { container } = render(<TimelineTimestamp at={at} />);
 expect(screen.getByLabelText("Time unavailable")).toHaveTextContent("—");
 expect(container.querySelector("time")).toBeNull();
});

it("shows dates and clocks together for older history and exact time in the accessible label", () => {
 render(<TimelineTimestamp at={first} />);
 const time = screen.getByLabelText(/^Recorded /);
 expect(time).toHaveAttribute("datetime", first);
 expect(time).toHaveTextContent(/Dec 8/);
 expect(time).toHaveTextContent(/\d{2}:\d{2}/);
 expect(time).toHaveAttribute("title", time.getAttribute("aria-label"));
});

it("keeps the recorded start clock stable when a running activity settles", () => {
 const item = activity("1", first);
 const view = render(<ActivityRow activity={{ ...item, status: "running" }} />);
 expect(view.container.querySelector("time")).toHaveAttribute("datetime", first);
 view.rerender(<ActivityRow activity={{ ...item, revision: 2, detail: { ...item.detail, durationMs: 60000 } }} />);
 expect(view.container.querySelectorAll("time")).toHaveLength(1);
 expect(view.container.querySelector("time")).toHaveAttribute("datetime", first);
});

it("keeps a collapsed run's start and each repeated call's own clock through keyboard expansion", async () => {
 const user = userEvent.setup();
 const { container } = render(<ChatLinkProvider><ActivityRun activities={[activity("1", first), activity("2", second)]} /></ChatLinkProvider>);
 expect(container.querySelectorAll("time")).toHaveLength(1);
 expect(container.querySelector("time")).toHaveAttribute("datetime", first);
 const group = screen.getByRole("button", { name: /Ran 2 tool calls/ });
 group.focus(); await user.keyboard("{Enter}");
 const repeated = screen.getByRole("button", { name: /Listed sessions/ });
 repeated.focus(); await user.keyboard(" ");
 expect(container.querySelector('[data-timestamp-row="1"] > time')).toHaveAttribute("datetime", first);
 expect(container.querySelector('[data-timestamp-row="2"] > time')).toHaveAttribute("datetime", second);
 await waitFor(() => expect(screen.getByText("Output 1")).toBeVisible());
 expect(screen.getByText("Output 2")).toBeVisible();
 group.focus(); await user.keyboard("{Enter}");
 expect(group).toHaveAttribute("aria-expanded", "false");
 expect(container.querySelector("time")).toHaveAttribute("datetime", first);
});

it("keeps thinking group and per-thought times visible at the corresponding disclosure level", async () => {
 const { container } = render(<ThinkingGroup activities={[activity("1", first), activity("2", second)].map(item => ({ ...item, activityKind: "reasoning", detail: { text: `Thought text ${item.id}` } }))} />);
 const summary = screen.getByText("2 thinking responses").closest("summary")!;
 expect(summary.querySelector("time")).toHaveAttribute("datetime", first);
 expect(container.querySelector('[data-timestamp-row="2"] > time')).not.toBeVisible();
 await userEvent.click(summary);
 expect(container.querySelector('[data-timestamp-row="2"] > time')).toBeVisible();
 expect(container.querySelector('[data-timestamp-row="2"] > time')).toHaveAttribute("datetime", second);
});
