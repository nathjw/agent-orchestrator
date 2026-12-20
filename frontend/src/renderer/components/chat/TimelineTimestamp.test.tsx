import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it } from "vitest";
import { ActivityRun } from "./ActivityRun";
import { ChatLinkProvider } from "./ChatMarkdown";
import { ActivityRow } from "./ChatTimelineItems";
import { TimelineClockScope, TimelineRow, TimelineTimestamp } from "./TimelineTimestamp";
import { ThinkingGroup } from "../../../thin-client/renderer/ThinkingGroup";
import type { ConversationActivity } from "../../types/conversation";

afterEach(cleanup);
// The timeline displays the local calendar day, even when the recorded time is UTC.
const first = new Date(2026, 11, 8, 1, 1).toISOString();
const second = new Date(2026, 11, 8, 1, 2).toISOString();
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
 expect(time).toHaveTextContent("01:01");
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

const moment = (seconds: number) => new Date(new Date(first).getTime() + seconds * 1000).toISOString();
const stampFor = (container: HTMLElement, id: string) => container.querySelector(`[data-timestamp-row="${id}"] > .chat-timestamp`)!;

it("shows clocks at 30-second intervals, always on important rows, and dates only at day boundaries", () => {
 const { container } = render(<TimelineClockScope>
  <TimelineRow id="0" at={moment(0)} important>Prompt</TimelineRow>
  <TimelineRow id="10" at={moment(10)}>Tool</TimelineRow>
  <TimelineRow id="29" at={moment(29)}>Thought</TimelineRow>
  <TimelineRow id="30" at={moment(30)}>Next tool</TimelineRow>
  <TimelineRow id="31" at={moment(31)} label="Sent">Response</TimelineRow>
  <TimelineRow id="60" at={moment(60)}>Another tool</TimelineRow>
  <TimelineRow id="61" at={moment(61)}>Interval</TimelineRow>
  <TimelineRow id="tomorrow" at={moment(86400)}>Next day</TimelineRow>
  <TimelineRow id="unknown">No recorded time</TimelineRow>
 </TimelineClockScope>);
 for (const id of ["0", "30", "31", "61", "tomorrow"]) expect(stampFor(container, id)).toHaveAttribute("data-clock-visible", "true");
 for (const id of ["10", "29", "60", "unknown"]) expect(stampFor(container, id)).toHaveAttribute("data-clock-visible", "false");
 for (const id of ["0", "tomorrow"]) expect(stampFor(container, id)).toHaveAttribute("data-date-visible", "true");
 for (const id of ["10", "29", "30", "31", "60", "61", "unknown"]) expect(stampFor(container, id)).toHaveAttribute("data-date-visible", "false");
 // Suppressed clocks still carry the exact time for hover, focus and accessibility.
 expect(stampFor(container, "10")).toHaveAttribute("datetime", moment(10));
 expect(stampFor(container, "10")).toHaveAttribute("title", stampFor(container, "10").getAttribute("aria-label"));
});

it("recalculates dates and cadence when hidden details open, close and earlier history is prepended", async () => {
 const row = (earlier = false) => <TimelineClockScope>
  {earlier && <TimelineRow id="earlier" at={moment(-10)}>Earlier</TimelineRow>}
  <details><summary>Thoughts</summary><TimelineRow id="inside" at={moment(0)}>Hidden thought</TimelineRow></details>
  <TimelineRow id="after" at={moment(10)}>After details</TimelineRow>
 </TimelineClockScope>;
 const view = render(row());
 expect(stampFor(view.container, "after")).toHaveAttribute("data-date-visible", "true");
 await userEvent.click(screen.getByText("Thoughts"));
 await waitFor(() => expect(stampFor(view.container, "after")).toHaveAttribute("data-clock-visible", "false"));
 expect(stampFor(view.container, "inside")).toHaveAttribute("data-date-visible", "true");
 expect(stampFor(view.container, "after")).toHaveAttribute("data-date-visible", "false");
 await userEvent.click(screen.getByText("Thoughts"));
 await waitFor(() => expect(stampFor(view.container, "after")).toHaveAttribute("data-clock-visible", "true"));
 view.rerender(row(true));
 await waitFor(() => expect(stampFor(view.container, "after")).toHaveAttribute("data-date-visible", "false"));
 expect(stampFor(view.container, "after")).toHaveAttribute("data-clock-visible", "false");
});

it("keeps nested transcripts independent and updates clocks when row times change", async () => {
 const row = (at: string) => <TimelineClockScope>
  <TimelineRow id="parent" at={moment(0)}>Parent</TimelineRow>
  <TimelineClockScope><TimelineRow id="child" at={moment(5)}>Child</TimelineRow></TimelineClockScope>
  <TimelineRow id="later" at={at}>Later</TimelineRow>
 </TimelineClockScope>;
 const view = render(row(moment(29)));
 expect(stampFor(view.container, "parent")).toHaveAttribute("data-date-visible", "true");
 expect(stampFor(view.container, "child")).toHaveAttribute("data-date-visible", "true");
 expect(stampFor(view.container, "later")).toHaveAttribute("data-clock-visible", "false");
 view.rerender(row(moment(30)));
 await waitFor(() => expect(stampFor(view.container, "later")).toHaveAttribute("data-clock-visible", "true"));
});
