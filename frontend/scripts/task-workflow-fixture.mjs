import { join } from "node:path";
import assert from "node:assert/strict";
export const taskWorkflowTypes = ["implementation", "planning", "pr_review"].map((type) => ({
	type,
	eligibility: {
		implementationReview: type === "implementation",
		autoMerge: type === "implementation",
		autoFixCI: type === "implementation",
		autoFixConflicts: type === "implementation",
		autoFixReviewComments: type === "implementation",
		requestedPrReview: type === "pr_review",
		requiresPr: type !== "planning",
	},
}));
const ref = "ao.implementation@1";
import { readdirSync, readFileSync } from "node:fs";
import { load, dump } from "js-yaml";
function source(name) {
	return readFileSync(new URL(`../../backend/internal/workflow/${name}.yaml`, import.meta.url), "utf8");
}
function definition(name, published = false) {
	const yaml = source(name);
	const document = load(yaml);
	return { ref: document.id, source: yaml, document: JSON.stringify(document), published, revision: 0 };
}
const examples = ["specification", "research", "panel", "design"].map((name) => definition("testdata/" + name));
const implementation = definition("implementation", true);
const replacement = load(source("testdata/replacement"));
const roster = JSON.parse(examples.find(d => d.ref === "team.review-panel@1").document).steps[0].parallel.map(branch => branch.agent);
const catalogue = {
	launchChecks: true, launchInputs: true, delegateReaderKeys: true,
	contracts: [],
	calls: {},
	definitions: [
		{ ...implementation, taskType: "implementation" },
		{ ...definition("planning", true), taskType: "planning" },
	],
	examples,
	templates: readdirSync(new URL("../../backend/internal/workflow/templates/", import.meta.url)).map(file => {
		const doc = load(source("templates/" + file.replace(/\.yaml$/, "")));
		return { ref: doc.id, name: doc.name, description: doc.description, published: true, source: JSON.stringify(doc) };
	}),
	replacement: JSON.stringify(replacement),
};
// Exercise the real renderer and generated request shape. Compiler and
// persistence tests exercise these same documents against the daemon.
export function workflowCatalogueFixture(input) {
	if (!input) return catalogue;
	const { operation, definition } = input;
	if (input.launch) {
		assert.equal(operation, "preview");
		assert.ok(Number.isInteger(input.launch.fileCount));
		assert.equal(typeof input.launch.promptProvided, "boolean");
		const entry = catalogue.definitions.find(d => d.published && d.ref === definition.ref);
		assert.ok(entry);
		return { definition: entry, readerKey: "fixture", width: 0, maxTurns: 0, reactive: false };
	}
	const doc = load(definition.source);
	const publishing = operation === "publish";
	if (operation === "validate") assert.equal(input.review, undefined);
	const saved = {
		...definition,
		document: JSON.stringify(doc),
		source: dump(doc),
		published: publishing,
		revision: definition.revision + Number(publishing || operation === "draft"),
	};
	if (publishing) {
		if (doc.id === "team.implementation@1") {
			const handler = structuredClone(replacement);
			handler.steps.find(step => step.call).roster = roster;
			assert.deepEqual(doc.watch.find(h => h.id === "review"), handler);
			assert.equal(doc.inputs.plan, "Artifact");
		} else if (doc.id === "team.design-first@2") {
			assert.equal(doc.steps[3].call, "team.implementation@1");
			assert.deepEqual(doc.steps[3].forward, ["opened", "ready", "merged"]);
			saved.taskType = "implementation";
		} else {
			const example = examples.find((d) => d.ref === doc.id);
			assert.deepEqual(doc, JSON.parse(example.document));
		}
	}
	if (publishing || operation === "draft") {
		catalogue.definitions = catalogue.definitions.filter((d) => d.ref !== saved.ref);
		catalogue.definitions.push(saved);
		if (publishing) catalogue.calls[saved.ref] = {
			signals: Object.keys(doc.signals ?? {}),
			reviewers: saved.ref === "team.review-panel@1" ? roster : undefined,
		};
	}
	return { definition: saved, width: 0, maxTurns: 0, reactive: !!doc.watch };
}
export async function verifyTaskWorkflows({ page, expect, evidence, launches, baseline }) {
	const shot = async (name) => {
		await expect(page.locator('[role="menu"]')).toHaveCount(0);
		await page.screenshot({ path: join(evidence, `workflow-${baseline ? "before" : "after"}-${name}.png`) });
	};
	await page.evaluate(() => {
		window.location.hash = "/new?host=smoke-asb&project=smoke-project";
	});
	await expect(page.getByRole("combobox", { name: "Message the agent", exact: true })).toBeVisible();
	await shot("creation");
	if (!baseline) {
		const prompt = page.getByRole("combobox", { name: "Message the agent", exact: true });
		await prompt.fill("Keep my unsent task");
		await expect(page.getByText("Edit workflows")).toHaveCount(0);
		await page.getByRole("button", { name: "Host settings for ASB smoke" }).click();
		await page.getByRole("menuitem", { name: "Workflows" }).click();
		const workflows = page.getByRole("region", { name: "Workflows", exact: true });
		await expect(workflows.getByLabel("Workflow project")).toHaveValue("smoke-project");
		await expect(workflows.getByRole("heading", { name: "Workflows" })).toBeVisible();
		await shot("library");
		const card = (id, kind) => workflows.getByRole("button").filter({ hasText: id }).filter({ hasText: kind });
		const back = () => workflows.getByRole("button", { name: "Back to workflows" }).click();
		const copy = async () => {
			await workflows.getByRole("button", { name: "Duplicate as new" }).click();
			await page.getByRole("button", { name: "Create draft" }).click();
		};
		const pick = async (field, ref) => {
			await field.click();
			await page.locator('button[aria-pressed][value="' + ref + '"]').click();
		};
		async function publish() {
			await workflows.getByRole("button", { name: "Validate and preview" }).click();
			await workflows.getByRole("button", { name: "Publish", exact: true }).click();
			await page.getByRole("button", { name: "Publish version" }).click();
			await expect(workflows.getByRole("status")).toHaveText(/Published/);
		}
		for (const example of examples) {
			await card(example.ref, "Example").click();
			await expect(workflows.getByLabel("Revision", { exact: true })).toBeDisabled();
			await workflows.getByRole("button", { name: "YAML", exact: true }).click();
			await expect(workflows.getByLabel("Workflow YAML")).toHaveValue(example.source);
			await copy();
			// Use the versions referenced by the unmodified Design first template.
			await expect(workflows.getByLabel("Revision", { exact: true })).toHaveValue(example.ref);
			if (example.ref === "team.review-panel@1") {
				await workflows.getByRole("button", { name: "Save draft" }).click();
				await expect(workflows.getByRole("status")).toHaveText("Draft saved");
				await back();
				await card(example.ref, "Resume draft").click();
			}
			await publish();
			await back();
			await expect(card(example.ref, "Published")).toHaveCount(1);
		}
		await workflows.getByRole("button", { name: "Open editor · " + ref }).click();
		await copy();
		await expect(workflows.getByLabel("Revision")).toHaveValue("team.implementation@1");
		await workflows.getByText("While running", { exact: true }).click();
		await pick(workflows.getByLabel("Review workflow"), "team.review-panel@1");
		await workflows.getByRole("button", { name: "Replace native review with panel" }).click();
		await expect(workflows.getByRole("button", { name: "Review Target", exact: true })).toBeVisible();
		await shot("editor");
		await publish();
		await back();
		await card("team.design-first@1", "Published").click();
		await workflows.getByRole("button", { name: "Edit workflow" }).click();
		await workflows.getByRole("button", { name: "Build", exact: true }).click();
		await pick(workflows.getByRole("button", { name: "Workflow version" }), "team.implementation@1");
		await workflows.getByRole("button", { name: "Replace with team.implementation@1" }).click();
		await expect(workflows.getByLabel("Bind plan")).toHaveValue("$design.spec");
		await publish();
		assert.equal(catalogue.definitions.length, 8);
		await workflows.getByRole("button", { name: "Back to workflow", exact: true }).click();
		await back();
		await workflows.getByRole("button", { name: "Back to workspace" }).click();
		await expect(workflows).toHaveCount(0);
		await expect(prompt).toHaveText("Keep my unsent task");
		await prompt.fill("");
		assert.equal(launches.length, 0);
		const workflow = page.getByRole("button", { name: "Workflow", exact: true });
		await expect(workflow).toHaveText(/Default/);
		await workflow.click();
		await expect(page.getByRole("button", { name: /team.review-panel/ })).toHaveCount(0);
		await page.getByRole("button", { name: /team.design-first@2/ }).click();
		await expect(workflow).toHaveAttribute("value", "team.design-first@2");
		await expect(page.getByRole("menu")).toHaveCount(0);
		const picker = page.getByRole("button", { name: "Task type", exact: true });
		await expect(picker).toBeVisible();
		await picker.focus();
		await page.keyboard.press("Enter");
		await page.getByRole("menuitem", { name: "Planning", exact: true }).focus();
		await page.keyboard.press("Enter");
		await expect(picker).toBeFocused();
		await expect(workflow).toHaveText(/Default/);
		await workflow.press("Enter");
		await page.getByRole("button", { name: /ao.planning@1/ }).click();
		await expect(workflow).toHaveAttribute("value", "ao.planning@1");
		await expect(page.getByRole("menu")).toHaveCount(0);
		await expect(page.getByRole("button", { name: "Expected output" })).toBeVisible();
		await page.getByRole("button", { name: "Expected output" }).click();
		await page.getByRole("menuitem", { name: "Plan", exact: true }).click();
		await shot("planning");
		if (process.env.AO_THIN_SMOKE_CATALOGUE_ONLY === "1") {
			await page.evaluate(() => {
				window.location.hash = "/host/smoke-asb/project/smoke-project/queue";
			});
			await page.getByRole("button", { name: "Work item", exact: true }).click();
			const editor = page.getByRole("dialog", { name: "New work item" });
			const selector = editor.getByRole("button", { name: "Workflow", exact: true });
			await pick(selector, "team.design-first@2");
			await expect(selector).toHaveAttribute("value", "team.design-first@2");
			await expect(editor.getByRole("option", { name: /team.review-panel/ })).toHaveCount(0);
			await expect(editor.getByText("Edit workflows")).toHaveCount(0);
			await shot("queue-selector");
			return;
		}
		await picker.click();
		await page.getByRole("menuitem", { name: "PR Review", exact: true }).click();
		await page.getByRole("textbox", { name: "Target PR" }).fill("https://github.com/fixture/repo/pull/1");
		await expect(page.getByRole("checkbox", { name: "Auto-archive on merge" })).toBeChecked();
		await expect(page.getByRole("checkbox", { name: "Auto Merge PRs" })).toHaveCount(0);
		await shot("review");
		await page.getByRole("button", { name: "Settings", exact: true }).click();
		const appearance = page.getByRole("dialog", { name: "Appearance", exact: true });
		await appearance.getByRole("button", { name: "dark", exact: true }).click();
		await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
		await expect(page.locator("html")).not.toHaveAttribute("data-theme-transition", "active");
		await appearance.getByRole("button", { name: "Close settings", exact: true }).click();
		await expect(appearance).toHaveCount(0);
		await shot("review-dark");
		const viewport = await page.evaluate(() => ({ width: window.innerWidth, height: window.innerHeight }));
		await page.setViewportSize({ width: 900, height: 900 });
		await expect(page.getByRole("button", { name: "Requested reviewer approval" })).toBeInViewport();
		assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth));
		await shot("review-narrow");
		await page.setViewportSize(viewport);
		await page.getByRole("combobox", { name: "Message the agent", exact: true }).fill("Review cancellation races");
		await page.getByRole("combobox", { name: "Message the agent", exact: true }).press("Enter");
		await expect.poll(() => launches.length).toBeGreaterThan(0);
		assert.equal(launches.at(-1).body.taskType, "pr_review");
		assert.equal(launches.at(-1).body.review.autoArchiveOnMerge, true);
	}
	await page.evaluate(() => {
		window.location.hash = "/host/smoke-asb/project/smoke-project/queue";
	});
	await page.getByRole("button", { name: "Work item", exact: true }).click();
	const editor = page.getByRole("dialog", { name: "New work item" });
	await expect(editor).toBeVisible();
	await shot("queue");
	if (!baseline) {
		await editor.getByRole("combobox", { name: "Task type" }).selectOption("planning");
		await editor.getByRole("combobox", { name: "Expected output" }).selectOption("work_proposals");
		await shot("queue-planning");
		await editor.getByRole("combobox", { name: "Task type" }).selectOption("pr_review");
		await editor.getByRole("textbox", { name: "Target PR" }).fill("7");
		await editor.getByRole("textbox", { name: "Work item title" }).fill("Review races");
		await editor.getByRole("textbox", { name: "Work item prompt" }).fill("Review races");
		await editor.getByRole("checkbox", { name: "Draft", exact: true }).check();
		await expect(editor.getByRole("checkbox", { name: "Auto merge", exact: true })).toHaveCount(0);
		await editor.getByRole("combobox", { name: "Task type" }).scrollIntoViewIfNeeded();
		await shot("queue-review");
		await editor.getByRole("button", { name: "Save draft", exact: true }).click();
		await expect(editor).toHaveCount(0);
	}
}
