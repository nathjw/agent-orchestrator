import { join } from "node:path";
import assert from "node:assert/strict";

export const costFixture = {
  taskId: "smoke-session",
  maxCostUsd: null,
  reportedCostUsd: 7.25,
  reached: false,
  stopPending: false,
  revision: 1,
};
export const costHarnesses = { harnesses: [] };
export async function handleTaskCostFixture(req, path, send) {
  if (path.endsWith("/cost-limit")) {
    if (req.method === "PUT") {
      let body = "";
      for await (const chunk of req) body += chunk;
      Object.assign(costFixture, JSON.parse(body));
      costFixture.reached =
        costFixture.maxCostUsd !== null &&
        costFixture.reportedCostUsd >= costFixture.maxCostUsd;
      costFixture.revision++;
    }
    send(costFixture);
    return true;
  }
  if (path === "/api/v1/settings/harness-costs") {
    if (req.method === "PUT") {
      let body = "";
      for await (const chunk of req) body += chunk;
      costHarnesses.harnesses = [JSON.parse(body)];
    }
    send(costHarnesses);
    return true;
  }
  return false;
}
export async function verifyChatCostLimit({ page, expect, evidence, baseline }) {
  await page.evaluate(() => {
    window.location.hash = "/host/smoke-asb/project/smoke-project/session/smoke-session";
  });
  const chat = page.getByTestId("chat-conversation-panel");
  const resume = chat.getByRole("button", { name: "Resume agent" });
  const notice = chat.getByRole("alert").filter({ hasText: "Cost limit reached" });
  await expect(baseline ? resume : notice).toBeVisible();
  const close = page.getByRole("button", { name: "Close inspector panel", exact: true });
  if (await close.count()) await close.click();
  await expect(page.getByLabel("Maximum task cost (USD)")).toBeHidden();
  await page.screenshot({ path: join(evidence, baseline ? "cost-before.png" : "cost-after.png") });
  if (baseline) return;
  await expect(resume).toHaveCount(0);
  await notice.getByRole("button", { name: "Open inspector panel" }).click();
  await page.getByLabel("Maximum task cost (USD)").fill("10");
  await page.getByRole("button", { name: "Save cost limit" }).click();
  await expect(notice).toHaveCount(0);
  await expect(resume).toBeVisible();
  assert.equal(costFixture.maxCostUsd, 10);
}

export async function verifyTaskCosts({
  page,
  expect,
  evidence,
  openHostPanel,
  baseline,
}) {
  const shot = (name) =>
    page.screenshot({ path: join(evidence, `cost-${name}.png`) });
  await page
    .getByRole("button", {
      name: "New general session on ASB smoke",
      exact: true,
    })
    .click();
  await expect(
    page.getByRole("combobox", { name: "Message the agent" }),
  ).toBeVisible();
  if (!baseline) {
    await page.getByRole("button", { name: "Options", exact: true }).click();
    await expect(
      page.getByRole("checkbox", { name: "Unlimited", exact: true }),
    ).toBeChecked();
  }
  await shot("new-unlimited");
  if (!baseline) {
    await page
      .getByRole("checkbox", { name: "Unlimited", exact: true })
      .uncheck();
    await page.getByLabel("Maximum task cost (USD)").fill("25");
    await shot("new-limited");
  }
  await page
    .getByRole("button", {
      name: "Work queue in Smoke project on ASB smoke",
      exact: true,
    })
    .click();
  await expect(
    page.getByRole("article").filter({ hasText: "Review the workspace" }),
  ).toBeVisible();
  await shot("queue-card");
  await page.getByRole("button", { name: "Work item", exact: true }).click();
  const editor = page.getByRole("dialog", { name: "New work item" });
  await expect(editor).toBeVisible();
  if (!baseline) {
    await editor
      .getByRole("checkbox", { name: "Unlimited", exact: true })
      .uncheck();
    await editor.getByLabel("Maximum task cost (USD)").fill("50");
    await editor.getByLabel("Maximum task cost (USD)").scrollIntoViewIfNeeded();
  }
  await shot("queue");
  await editor.getByRole("button", { name: "Cancel", exact: true }).click();
  await page.evaluate(() => {
    window.location.hash =
      "/host/smoke-asb/project/smoke-project/session/smoke-session";
  });
  await expect(
    page.getByRole("combobox", { name: "Message the agent", exact: true }),
  ).toBeVisible();
  const open = page.getByRole("button", {
    name: "Open inspector panel",
    exact: true,
  });
  if (await open.count()) await open.click();
  if (!baseline) {
    await page.getByLabel("Maximum task cost (USD)").scrollIntoViewIfNeeded();
  }
  await shot("inspector-unlimited");
  if (!baseline) {
    await page
      .getByRole("checkbox", { name: "Unlimited", exact: true })
      .uncheck();
    await page.getByLabel("Maximum task cost (USD)").fill("5");
    await page
      .getByRole("button", { name: "Save cost limit", exact: true })
      .click();
    await expect(page.getByText(/Cost limit reached\. Raise/)).toBeVisible();
    assert.equal(costFixture.maxCostUsd, 5);
    await shot("inspector-reached");
    await page
      .getByRole("checkbox", { name: "Unlimited", exact: true })
      .check();
    await page
      .getByRole("button", { name: "Save cost limit", exact: true })
      .click();
    await expect(page.getByText(/Cost limit reached\. Raise/)).toHaveCount(0);
    assert.equal(costFixture.maxCostUsd, null);
  }
  if (!baseline) {
    await page
      .getByRole("checkbox", { name: "Unlimited", exact: true })
      .uncheck();
    await page.getByLabel("Maximum task cost (USD)").fill("25");
    await page
      .getByRole("button", { name: "Save cost limit", exact: true })
      .click();
    await expect.poll(() => costFixture.maxCostUsd).toBe(25);
  }
  await page
    .getByRole("button", {
      name: "Board in Smoke project on ASB smoke",
      exact: true,
    })
    .click();
  const boardCard = page
    .getByTestId("board-session-card")
    .filter({
      has: page.getByRole("button", { name: "Smoke agent", exact: true }),
    });
  await expect(boardCard).toBeVisible();
  if (process.env.AO_THIN_SMOKE_COST_CARDS === "1") {
    await expect(boardCard.getByText("$25", { exact: true })).toBeVisible();
    await expect(
      boardCard.getByText("Task total", { exact: true }),
    ).toBeVisible();
  }
  await shot("board-card");
  await openHostPanel("Harnesses");
  await page.locator('button[data-agent="codex"]').click();
  await page.getByRole("tab", { name: "Account", exact: true }).click();
  if (!baseline) {
    const toggle = page.getByRole("checkbox", {
      name: "Count reported costs towards task limits",
    });
    await expect(toggle).toBeChecked();
    await toggle.click();
    await expect(toggle).not.toBeChecked();
    assert.equal(costHarnesses.harnesses[0].harness, "codex");
  }
  await shot("harness");
}
