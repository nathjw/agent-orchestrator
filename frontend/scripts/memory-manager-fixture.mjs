import assert from "node:assert/strict";
import { join } from "node:path";

export function memoryManagerFixture() {
 const collections = new Map([
  ["/host/memories", new Map([["MEMORY.md", { content: "# Memory index\n\n- [Writing preferences](writing.md) — Keep explanations direct.\n", revision: "1" }], ["writing.md", { content: "---\nname: writing\ndescription: Writing preferences\n---\n\n# Writing preferences\n\nUse clear, direct language.\n", revision: "1" }]])],
  ["/project/memories", new Map([["MEMORY.md", { content: "# Project memory index\n", revision: "1" }]])],
 ]);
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
 await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(1600, 1100));
 await openHostPanel("Session defaults");
 await page.getByRole("button", { name: "Manage memories", exact: true }).click();
 const editor = page.getByRole("dialog", { name: /Host memories/ });
 await expect(editor).toBeVisible();
 await editor.getByRole("button", { name: "MEMORY.md · Index", exact: true }).click();
 const markdown = editor.getByRole("textbox", { name: "Memory Markdown", exact: true });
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
 await page.getByRole("button", { name: "Back to sessions", exact: true }).click();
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
}
