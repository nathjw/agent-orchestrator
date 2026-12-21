import assert from "node:assert/strict";
import { join } from "node:path";

const longPath = "Workspace/agent-notes/remember-how-to-find-project-plans-and-review-history.md";

const writingMemory = `---
name: writing
description: How to write clear project updates
metadata:
  type: feedback
---

# Writing preferences

**Why:** Readers should be able to find the next step quickly.

**How to apply:** Use *direct language* and put commands like \`npm test\` in backticks. When reporting a failure, include the exact command and explain what the reader can do next.

- [ ] Remove ~~outdated~~ instructions.
- [ ] Update the [memory index](MEMORY.md).

> Keep examples short.
`;

export function memoryManagerFixture() {
 const collections = new Map([
  ["/host/memories", new Map([["MEMORY.md", { content: "# Memory index\n\n- [Writing preferences](writing.md) — Keep explanations direct.\n", revision: "1" }], ["writing.md", { content: writingMemory, revision: "1" }]])],
  ["/project/memories", new Map([["MEMORY.md", { content: "# Project memory index\n", revision: "1" }]])],
 ]);
 collections.get("/host/memories").set(longPath, { content: "# Project plans\n\nKeep plans with the project.\n", revision: "1" });
 collections.get("/host/memories").get("MEMORY.md").content += `- [Project plans](${longPath}) — Keep plans and review notes together.\n`;
 const writes = [];
 let syncs = 0;
 return {
  writes,
  syncs: () => syncs,
  async serve({ req, path, send, readBody, hostDirectory, projectDirectory }) {
   const query = new URL(req.url, "http://fixture").searchParams;
   const body = req.method === "GET" ? {} : await readBody(req);
   const project = body.projectId ?? query.get("projectId");
   const directory = project ? projectDirectory || hostDirectory : hostDirectory;
   const files = collections.get(directory) ?? new Map();
   if (path === "/api/v1/memories") return send({ directory, scope: project && directory !== hostDirectory ? "project" : "host", files: [...files.keys()], repository: Boolean(project), syncError: "", lastSync: syncs ? "2026-12-11T00:00:00Z" : "" });
   const name = body.path ?? query.get("path");
   if (path === "/api/v1/memories/file" && req.method === "GET") return files.has(name) ? send({ path: name, ...files.get(name) }) : send({ message: "Memory not found" }, 404);
   assert.equal(body.directory, directory, "Mutation must use the opened collection root");
   if (path === "/api/v1/memories/sync") { syncs++; return send({}, 200); }
   if (body.revision !== (files.get(name)?.revision ?? "")) return send({ message: "Memory changed on disk" }, 409);
   writes.push({ method: req.method, ...body });
   if (path.endsWith("/delete")) { files.delete(name); return send({}, 200); }
   const file = { content: body.content, revision: String(Number(body.revision || "0") + 1) };
   files.set(name, file);
   return send({ path: name, ...file });
  },
 };
}

export async function verifyMemoryManager({ page, app, expect, evidence, openHostPanel, closeSettings, fixture, projectConfig }) {
 const baseline = process.env.AO_THIN_SMOKE_MEMORY_LAYOUT_BASELINE === "1";
 await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1600, 1100));
 await openHostPanel("Session defaults");
 await page.getByRole("button", { name: "Manage memories", exact: true }).click();
 const editor = page.getByRole("dialog", { name: /Host memories/ });
 await expect(editor).toBeVisible();
 await editor.getByRole("button", { name: "writing.md", exact: true }).click();
 const markdown = editor.getByRole("textbox", { name: "Memory Markdown", exact: true });
 await expect(markdown).toContainText("# Writing preferences");
 await expect(markdown).toBeEditable();
 await verifyMemoryLayout({ page, app, editor, markdown, expect, evidence });
 await editor.getByRole("button", { name: "MEMORY.md · Index", exact: true }).click();
 await expect(markdown).toContainText("# Memory index");
 await markdown.fill("# Memory index\n\n- [Writing preferences](writing.md) — Use concise language.\n");
 assert.equal(fixture.writes.length, 0, "Typing must not save");
 await editor.getByRole("tab", { name: "Preview", exact: true }).click();
 await expect(editor.getByRole("heading", { name: "Memory index", exact: true })).toBeVisible();
 await page.screenshot({ path: join(evidence, "memory-manager-host-preview.png") });
 await editor.getByRole("button", { name: "writing.md", exact: true }).click();
 await expect(page.getByText("Discard unsaved memory changes?", { exact: true })).toBeVisible();
 await page.getByRole("button", { name: "Keep editing", exact: true }).click();
 await editor.getByRole("button", { name: "Save", exact: true }).click();
 await expect.poll(() => fixture.writes.length).toBe(1);
 await editor.getByRole("button", { name: "New memory", exact: true }).click();
 await editor.getByRole("textbox", { name: "Memory filename", exact: true }).fill("new-memory.md");
 await markdown.fill("# New memory\n\nUse a private repository for personal memories.\n");
 await editor.getByRole("button", { name: "Save", exact: true }).click();
 await expect.poll(() => fixture.writes.length).toBe(2);
 await editor.getByRole("button", { name: "Delete", exact: true }).click();
 await page.getByRole("button", { name: "Delete memory", exact: true }).click();
 await expect.poll(() => fixture.writes.length).toBe(3);
 await editor.getByRole("button", { name: "Close", exact: true }).click();
 await closeSettings();
 await page.getByRole("button", { name: "Host settings for ASB smoke", exact: true }).click();
 await page.screenshot({ path: join(evidence, "memory-host-menu.png") });
 if (baseline) { await page.keyboard.press("Escape"); await expect(page.getByRole("menu")).toHaveCount(0); }
 else {
  await page.getByRole("menuitem", { name: "Manage memories", exact: true }).click();
  await expect(page.getByRole("menu")).toHaveCount(0);
  await expect(editor).toBeVisible();
  await editor.getByRole("button", { name: "Close", exact: true }).click();
 }
 await page.getByRole("button", { name: "Actions for Smoke project on ASB smoke", exact: true }).click();
 await page.screenshot({ path: join(evidence, "memory-project-menu.png") });
 if (baseline) { await page.keyboard.press("Escape"); await expect(page.getByRole("menu")).toHaveCount(0); }
 else {
  await page.getByRole("menuitem", { name: "Manage memories", exact: true }).click();
  await expect(page.getByRole("menu")).toHaveCount(0);
  await expect(editor).toBeVisible();
  await expect(editor.getByText(/You are editing host memories/)).toBeVisible();
  await editor.getByRole("button", { name: "Close", exact: true }).click();
 }
 await page.getByRole("button", { name: "Actions for Smoke project on ASB smoke", exact: true }).click();
 await page.getByRole("menuitem", { name: "Project settings", exact: true }).click();
 await page.getByRole("button", { name: "Edit memory folder", exact: true }).click();
 await page.getByRole("textbox", { name: "Memory folder on this host", exact: true }).fill("/project/memories");
 await page.getByRole("textbox", { name: "Memory folder on this host", exact: true }).press("Tab");
 await expect.poll(() => projectConfig().memoryDirectory).toBe("/project/memories");
 await page.getByRole("button", { name: "Manage memories", exact: true }).click();
 const projectEditor = page.getByRole("dialog", { name: /Project memories/ });
 await expect(projectEditor).toBeVisible();
 await projectEditor.getByRole("button", { name: "MEMORY.md · Index", exact: true }).click();
 await expect(projectEditor.getByRole("textbox", { name: "Memory Markdown" })).toContainText("# Project memory index");
 await projectEditor.getByRole("button", { name: "Commit & sync now", exact: true }).click();
 await expect.poll(() => fixture.syncs()).toBe(1);
 await page.screenshot({ path: join(evidence, "memory-manager-project.png") });
 const theme = await page.evaluate(() => document.documentElement.getAttribute("data-theme"));
 await page.evaluate(() => document.documentElement.setAttribute("data-theme", "dark"));
 await page.screenshot({ path: join(evidence, "memory-manager-project-dark.png") });
 await projectEditor.getByRole("tab", { name: "Preview", exact: true }).click();
 await page.screenshot({ path: join(evidence, "memory-manager-project-dark-preview.png") });
 await page.evaluate(theme => { if (theme) document.documentElement.setAttribute("data-theme", theme); else document.documentElement.removeAttribute("data-theme"); }, theme);
 await projectEditor.getByRole("button", { name: "Close", exact: true }).click();
 await closeSettings();
 if (!baseline) {
  await page.getByRole("button", { name: "Actions for Smoke project on ASB smoke", exact: true }).click();
  await page.getByRole("menuitem", { name: "Manage memories", exact: true }).click();
  await expect(projectEditor).toBeVisible();
  await expect(projectEditor.getByText("/project/memories", { exact: true })).toBeVisible();
  await projectEditor.getByRole("button", { name: "Close", exact: true }).click();
 }
}

async function verifyMemoryLayout({ page, app, editor, markdown, expect, evidence }) {
 const baseline = process.env.AO_THIN_SMOKE_MEMORY_LAYOUT_BASELINE === "1";
 const originalTheme = await page.evaluate(() => document.documentElement.getAttribute("data-theme"));
 for (const theme of ["light", "dark"]) {
  await page.evaluate(theme => document.documentElement.setAttribute("data-theme", theme), theme);
  await page.screenshot({ path: join(evidence, `memory-layout-${theme}-raw.png`) });
  if (!baseline) {
   const { minimum, overflows } = await markdown.evaluate(editor => {
    const canvas = document.createElement("canvas");
    canvas.width = canvas.height = 1;
    const context = canvas.getContext("2d");
    const luminance = (...colors) => {
     for (const color of colors) {
      context.fillStyle = color;
      context.fillRect(0, 0, 1, 1);
     }
     const channels = [...context.getImageData(0, 0, 1, 1).data].slice(0, 3).map(value => { const n = value / 255; return n <= 0.04045 ? n / 12.92 : ((n + 0.055) / 1.055) ** 2.4; });
     return channels[0] * 0.2126 + channels[1] * 0.7152 + channels[2] * 0.0722;
    };
    const canvasColor = getComputedStyle(editor.closest(".cm-editor")).backgroundColor;
    const ratios = [...editor.querySelectorAll(".cm-line span")].map(token => {
     const foreground = luminance(getComputedStyle(token).color);
     const background = luminance(canvasColor, getComputedStyle(token.closest(".cm-line")).backgroundColor);
     return (Math.max(foreground, background) + 0.05) / (Math.min(foreground, background) + 0.05);
    });
    const scroller = editor.closest(".cm-scroller");
    return { minimum: Math.min(...ratios), overflows: scroller.scrollWidth > scroller.clientWidth };
   });
   console.log(`${theme} minimum Markdown contrast: ${minimum.toFixed(2)}:1`);
   assert.ok(Number.isFinite(minimum) && minimum >= 4.5, `${theme} Markdown tokens must have readable contrast, got ${minimum}`);
   assert.equal(overflows, false, "Long memory text should wrap inside the editor");
  }
  await editor.getByRole("tab", { name: "Preview", exact: true }).click();
  await page.screenshot({ path: join(evidence, `memory-layout-${theme}-preview.png`) });
  await editor.getByRole("tab", { name: "Raw Markdown", exact: true }).click();
 }
 if (!baseline) {
  const frame = await editor.boundingBox();
  const viewport = await page.evaluate(() => ({ width: innerWidth, height: innerHeight }));
  assert.ok(frame.width >= viewport.width - 40 && frame.height >= viewport.height - 40, "Memory editor must use the available window");
  const files = editor.getByRole("navigation", { name: "Memory files" });
  const initial = (await files.boundingBox()).width;
  assert.ok(initial >= frame.width * 0.28, "File list should start wider");
  const separator = editor.getByRole("separator", { name: "Resize memory file list" });
  const handle = await separator.boundingBox();
  await page.mouse.move(handle.x + handle.width / 2, handle.y + handle.height / 2);
  await page.mouse.down();
  await page.mouse.move(handle.x + 220, handle.y + handle.height / 2, { steps: 12 });
  await page.mouse.up();
  await expect.poll(async () => (await files.boundingBox()).width).toBeGreaterThan(initial + 150);
  const expanded = (await files.boundingBox()).width;
  await separator.focus();
  await separator.press("ArrowLeft");
  await expect.poll(async () => (await files.boundingBox()).width).toBeLessThan(expanded);
  const savedWidth = (await files.boundingBox()).width;
  await editor.getByRole("button", { name: "Show full file names" }).click();
  const longName = files.getByRole("button", { name: longPath, exact: true });
  assert.equal(await longName.locator("span.break-all").evaluate(element => element.scrollWidth <= element.clientWidth), true, "Full paths should wrap without clipping");
  await page.screenshot({ path: join(evidence, "memory-layout-expanded.png") });
  await editor.getByRole("button", { name: "Close", exact: true }).click();
  await page.getByRole("button", { name: "Manage memories", exact: true }).click();
  await expect.poll(async () => Math.abs((await files.boundingBox()).width - savedWidth)).toBeLessThan(2);
  await editor.getByRole("button", { name: "MEMORY.md · Index", exact: true }).click();
  await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1000, 760));
  await expect(editor.getByRole("button", { name: "Save", exact: true })).toBeVisible();
  await editor.getByRole("button", { name: "Show full file names" }).click();
  await expect.poll(async () => longName.locator("span.break-all").evaluate(element => element.getBoundingClientRect().height / parseFloat(getComputedStyle(element).lineHeight))).toBeGreaterThan(1.5);
  await page.screenshot({ path: join(evidence, "memory-layout-small-window.png") });
  await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1600, 1100));
 }
 await page.evaluate(theme => { if (theme) document.documentElement.setAttribute("data-theme", theme); else document.documentElement.removeAttribute("data-theme"); }, originalTheme);
}
