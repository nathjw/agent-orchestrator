import assert from "node:assert/strict";
import { join } from "node:path";

export function taskGroupFixture(navigation) {
  const projectId = "smoke-project";
  const groups = [{ id: "release", projectId, name: navigation ? "Export CSV" : "December release", revision: 1 }];
  const membership = { taskGroupId: "release", taskGroupRevision: 1 };
  let sourceDeleted = false;
  let policy = { revision: 1 };
  let overflow = false;
  return {
    membership,
    addOverflow() {
      overflow = true;
      groups.push({ id: "empty", projectId, name: "No members", revision: 1 });
    },
    rows(session) {
      const task = { ...session, artifactFiles: [] };
      return [
        { ...task, displayName: "API", status: "changes_requested", displayStatus: "Changes requested", kanbanColumn: "validating" },
        { ...task, id: "desktop", displayName: "Desktop", status: "pr_open", displayStatus: "In review", kanbanColumn: "needs_review" },
        { ...task, id: "help", displayName: "Help text", taskLifecycle: "on_hold", displayStatus: "On hold", taskType: "planning" },
        { ...task, id: "format", displayName: "File format", taskLifecycle: "completed", displayStatus: "Merged", kanbanColumn: "ready" },
        { ...task, id: "fix", displayName: "Login fix", taskGroupId: undefined, displayStatus: "Working", activity: { state: "active" } },
        { ...task, id: "lead", taskGroupId: undefined, kind: "orchestrator" },
        ...(overflow ? Array.from({ length: 15 }, (_, i) => ({
          ...task, id: `check-${i}`, displayName: `Check ${i}`, kanbanColumn: "validating",
        })) : []),
      ];
    },
    async handle(req, path, send) {
      if (navigation && path === "/api/v1/sessions/help/workflow") {
        send({ task: { taskId: "help", lifecycle: "on_hold", epoch: 1, revision: 1 } });
        return true;
      }
      const base = "/api/v1/projects/smoke-project/task-groups";
      if (path === "/api/v1/projects/smoke-project/tasks/smoke-session/group" && req.method === "PUT") {
        delete membership.taskGroupId;
        membership.taskGroupRevision++;
        send({ ok: true });
        return true;
      }
      if (sourceDeleted && path === "/api/v1/sessions/smoke-session" && req.method === "GET") {
        send({ code: "SESSION_NOT_FOUND", message: "Unknown session" }, 404);
        return true;
      }
      if (path === "/api/v1/orchestrators/delegate" && req.method === "POST") {
        let raw = "";
        for await (const chunk of req) raw += chunk;
        const { taskGroup, brief } = JSON.parse(raw);
        assert.equal(brief, "Plan this feature");
        assert.equal(taskGroup.group.id, "release");
        if (sourceDeleted) {
          assert.equal(taskGroup.includeTaskId, undefined);
          assert.equal(taskGroup.includeTaskRevision, undefined);
          send({ workerId: "smoke-terminal" });
          return true;
        }
        assert.equal(taskGroup.includeTaskId, "smoke-session");
        assert.equal(taskGroup.includeTaskRevision, membership.taskGroupRevision);
        if (membership.taskGroupRevision === 2) {
          // Another client grouped then cleared the source after the composer opened.
          membership.taskGroupRevision += 2;
          send({ code: "TASK_GROUP_CHANGED", message: "The source changed." }, 409);
        } else {
          sourceDeleted = true;
          send({ code: "TASK_GROUP_CHANGED", message: "The source is gone." }, 409);
        }
        return true;
      }
      if (path === base + "/release/cost-limit" && req.method === "PUT") {
        let raw = "";
        for await (const chunk of req) raw += chunk;
        const { maxCostUsd, revision } = JSON.parse(raw);
        assert.equal(revision, policy.revision);
        policy = maxCostUsd === null
          ? { revision: revision + 1, resumeRequired: true }
          : { revision: revision + 1, maxCostUsd, reached: true, pendingStops: 2 };
        send({ ok: true });
        return true;
      }
      if (path === base + "/release/resume" && req.method === "POST") {
        policy = { revision: policy.revision + 1 };
        send({ ok: true });
        return true;
      }
      if (path === base + "/release/preview/smoke-session") {
        send({ taskUsd: 10, projectedUsd: 17, wouldHold: false });
        return true;
      }
      if (path === base + "/costs" || path === base + "/release/costs") {
        const tasks = [
          { taskId: "smoke-session", displayName: "API", reportedCostUsd: 10, archived: false },
          { taskId: "desktop", displayName: "Desktop", reportedCostUsd: 7, archived: false },
          { taskId: "help", displayName: "Help text", excludedHarnesses: ["opencode-v2"], archived: false },
          { taskId: "format", displayName: "File format", archived: false },
          { taskId: "history", displayName: "Prototype", reportedCostUsd: 0, archived: true },
        ];
        const summary = { ...policy, groupId: "release", reportedCostUsd: 17, taskCount: tasks.length, reportingTaskCount: 3 };
        send({ projectId, groups: path === base + "/costs"
          ? [summary, { groupId: "empty", taskCount: 0, reportingTaskCount: 0, reportedCostUsd: 0 }]
          : [{ ...summary, tasks }] });
        return true;
      }
      if (path === base && req.method === "GET") {
        send({ groups });
        return true;
      }
      if (path === base && req.method === "POST") {
        let raw = "";
        for await (const chunk of req) raw += chunk;
        const { name, clientRequestId } = JSON.parse(raw);
        assert.ok(clientRequestId);
        groups.push({ id: "new", projectId, name, revision: 1 });
        send(groups.at(-1));
        return true;
      }
      return false;
    },
  };
}

export async function verifyTaskGroups({ app, page, expect, evidence, baseline, groupNavigation }) {
  const shot = (name) =>
    page.screenshot({ path: join(evidence, `groups-${baseline ? "before" : "after"}-${name}.png`) });
  if (groupNavigation) {
    await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1180, 820));
    await page.evaluate(() => localStorage.setItem("ao.thin.sidebar.width", "220"));
    await page.reload();
    await page.getByRole("button", { name: "Board in Smoke project on ASB smoke" }).press("Enter");
    const board = page.getByTestId("board");
    const task = (name) => board.getByRole("button", { name, exact: true });
    await expect(task("API")).toBeVisible();
    await expect(task("Login fix")).toBeVisible();
    await expect(page.locator('[data-slot="sidebar-container"]')).toHaveCSS("width", "220px");
    const toggle = page.getByRole("button", { name: "Toggle Export CSV · Active" });
    if (!baseline) await expect(toggle).toBeVisible();
    await shot("board");
    if (baseline) return;
    const sidebar = page.locator('[data-slot="sidebar-container"]');
    const row = (name) => sidebar.getByRole("button", { name, exact: true });
    const left = (button) => button.evaluate(node => node.getBoundingClientRect().left);
    const sections = [["Completed", "File format"], ["On hold", "Help text"]];
    for (const [section, title] of sections) {
      const heading = row(`${section} (1)`);
      await heading.press("Enter");
      const group = row(`Toggle Export CSV · ${section}`);
      const member = row(title);
      await expect(member).toBeVisible();
      const groupLeft = await left(group);
      assert.ok(groupLeft > await left(heading), `${section} group should be indented`);
      assert.ok(await left(member) > groupLeft, `${section} task should be indented`);
    }
    await sidebar.screenshot({ path: join(evidence, "groups-sections.png") });
    for (const [section] of sections) await row(`${section} (1)`).press("Enter");
    await toggle.press("Space");
    await expect(toggle).toHaveAttribute("aria-expanded", "false");
    const open = page.getByRole("button", { name: /Open on board · Export CSV · Active .*Needs attention .1/ });
    await open.press("Enter");
    const filter = board.getByRole("combobox", { name: "Filter by task group" });
    await expect(filter).toHaveValue("id:release");
    await expect(task("Login fix")).toHaveCount(0);
    await expect(task("Desktop")).toBeVisible();
    const spend = board.getByRole("button", { name: "Group spend · $17.00" });
    await expect(spend).toBeVisible();
    await expect(open).toHaveAccessibleDescription("Group spend · $17");
    await shot("filtered");
    await spend.press("Enter");
    const breakdown = page.getByRole("dialog", { name: "Export CSV" });
    await expect(breakdown.getByText("Excluded · OpenCode")).toBeVisible();
    await expect(breakdown.getByText("Archived", { exact: true })).toBeVisible();
    await shot("breakdown");
    if (process.env.AO_THIN_SMOKE_GROUP_BUDGET === "1") {
      const unlimited = breakdown.getByRole("checkbox", { name: "Unlimited" });
      const save = breakdown.getByRole("button", { name: "Save cost limit" });
      await unlimited.uncheck();
      await breakdown.getByLabel("Group limit (USD)").fill("17");
      await expect(breakdown.getByRole("alert")).toContainText("all teams");
      await shot("limit");
      await save.click();
      await expect(breakdown.getByRole("alert")).toContainText("Teams still stopping");
      await shot("stopping");
      await unlimited.check();
      await save.click();
      const resume = breakdown.getByRole("button", { name: "Allow resumption" });
      await expect(resume).toBeVisible();
      await shot("recovery");
      await resume.click();
      await expect(resume).toHaveCount(0);
    }
    await page.keyboard.press("Escape");
    await expect(spend).toBeFocused();
    const scroll = board.getByTestId("board-horizontal-scroll");
    await scroll.evaluate(node => { node.scrollLeft = 40; });
    await task("API").press("Enter");
    await expect(page).toHaveURL(/session\/smoke-session$/);
    await expect(toggle).toHaveAttribute("aria-expanded", "true");
    await page.goBack();
    await expect(filter).toHaveValue("id:release");
    await expect(toggle).toHaveAttribute("aria-expanded", "false");
    await expect.poll(() => scroll.evaluate(node => node.scrollLeft)).toBe(40);
    await board.getByRole("button", { name: "New task", exact: true }).click();
    await expect(page.getByRole("combobox", { name: "Task group", exact: true })).toHaveValue("release");
    await page.goBack();
    await filter.selectOption("none");
    await expect(task("API")).toHaveCount(0);
    await expect(task("Login fix")).toBeVisible();
    await filter.selectOption("all");
    await expect(task("API")).toBeVisible();
    await expect(task("Login fix")).toBeVisible();

    // Chromium clamps scrollTop when the last card leaves a lane.
    groupNavigation.addOverflow();
    await page.reload();
    await filter.selectOption("id:release");
    const lane = board.locator('[data-column="validating"] .board-scrollbar');
    await expect(task("Check 14")).toHaveCount(1);
    await expect.poll(() => lane.evaluate(node => node.scrollHeight - node.clientHeight)).toBeGreaterThan(600);
    await lane.evaluate(node => { node.scrollTop = 600; });
    await expect.poll(() => lane.evaluate(node => node.scrollTop)).toBe(600);
    await filter.selectOption("id:empty");
    await expect(task("Check 14")).toHaveCount(0);
    await expect.poll(() => lane.evaluate(node => node.scrollTop)).toBe(0);
    await filter.selectOption("id:release");
    await expect(task("Check 14")).toHaveCount(1);
    await expect.poll(() => lane.evaluate(node => node.scrollTop)).toBe(600);
    return;
  }
  const group = page.getByRole("combobox", { name: "Task group", exact: true });
  const composer = page.getByRole("combobox", { name: "Message the agent", exact: true });
  await page.evaluate(() => {
    window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-session";
  });
  await expect(composer).toBeVisible();
  const open = page.getByRole("button", { name: "Open inspector panel", exact: true });
  if (await open.count()) await open.click();
  await page.getByLabel("Maximum task cost (USD)").scrollIntoViewIfNeeded();
  if (!baseline) await expect(group).toHaveValue("release");
  await shot("inspector");
  await page.getByRole("button", { name: "Smoke agent", exact: true }).first().click({ button: "right" });
  const related = page.getByRole("menuitem", { name: "New related task" });
  if (!baseline) await expect(related).toBeVisible();
  await shot("menu");
  if (baseline) {
    await page.keyboard.press("Escape");
    await page.evaluate(() => {
      window.location.hash = "/new?host=smoke-asb&project=smoke-project";
    });
  } else {
    await related.click();
    await expect(group).toHaveValue("release");
  }
  await expect(composer).toBeVisible();
  await expect(page.getByLabel("Maximum task cost (USD)")).toBeVisible();
  await shot("composer");
  if (!baseline) {
    await page.getByRole("button", { name: "Create group", exact: true }).click();
    await page.getByRole("textbox", { name: "Group name" }).fill("Planning");
    await shot("create");
    await page.getByRole("textbox", { name: "Group name" }).press("Enter");
    await expect(group).toHaveValue("new");

    await page.evaluate(() => {
      window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-session";
    });
    await expect(group).toHaveValue("release");
    await group.selectOption("");
    await expect(group).toHaveValue("");
    await page.getByRole("button", { name: "Smoke agent", exact: true }).first().click({ button: "right" });
    await related.click();
    await expect(group).toHaveValue("");
    await group.selectOption("release");
    await composer.fill("Plan this feature");
    await composer.press("Enter");
    const accept = page.getByRole("button", { name: "Use current group" });
    await expect(accept).toBeEnabled();
    await expect(page.getByText("This group changed. Review your selection.", { exact: true })).toHaveCount(1);
    await expect(composer).toContainText("Plan this feature");
    await shot("conflict");
    await accept.click();
    await composer.press("Enter");
    const without = page.getByRole("button", { name: "Continue without smoke-session" });
    await expect(without).toBeEnabled();
    await expect(composer).toContainText("Plan this feature");
    await expect(group).toBeDisabled();
    await shot("deleted-source");
    await without.press("Enter");
    await expect(group).toBeEnabled();
    await expect(group).toHaveValue("release");
    await composer.press("Enter");
    await expect(page).toHaveURL(/session\/smoke-terminal$/);
  }
  await page.getByRole("button", { name: "Work queue in Smoke project on ASB smoke", exact: true }).click();
  await page.getByRole("button", { name: "Work item", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "New work item" });
  await expect(dialog).toBeVisible();
  if (!baseline) {
    await expect(group).toHaveValue("");
    await group.selectOption("release");
  }
  await dialog.getByRole("combobox", { name: "Work item lane" }).scrollIntoViewIfNeeded();
  await shot("queue");
}
