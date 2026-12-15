import assert from "node:assert/strict";
import { join } from "node:path";

export function taskGroupFixture() {
  const projectId = "smoke-project";
  const groups = [{ id: "release", projectId, name: "December release", revision: 1 }];
  const membership = { taskGroupId: "release", taskGroupRevision: 1 };
  let sourceDeleted = false;
  return {
    membership,
    async handle(req, path, send) {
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

export async function verifyTaskGroups({ page, expect, evidence, baseline }) {
  const shot = (name) =>
    page.screenshot({ path: join(evidence, `groups-${baseline ? "before" : "after"}-${name}.png`) });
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
