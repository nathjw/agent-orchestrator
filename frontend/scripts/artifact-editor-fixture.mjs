import assert from "node:assert/strict";

/** Start in a task agent's Markdown preview with the sidebar expanded. */
export async function verifyNarrowArtifactEditor({ page, expect, resize }) {
	const sidebar = page.getByRole("complementary");
	const handle = sidebar.getByTestId("resize-handle");
	const crumbs = page.getByRole("navigation", { name: "Artifact breadcrumbs" });
	const button = name => page.getByRole("button", { name, exact: true });

	await resize(850, 600);
	const edge = await handle.boundingBox();
	assert.ok(edge);
	await page.mouse.move(edge.x + edge.width / 2, edge.y + edge.height / 2);
	await page.mouse.down();
	await page.mouse.move(460, edge.y + edge.height / 2, { steps: 5 });
	await page.mouse.up();
	await expect(sidebar).toHaveCSS("width", "420px");

	const file = crumbs.getByRole("button", { name: "archived-report.md", exact: true });
	await file.press("ArrowDown");
	await page.getByRole("menuitem", { name: "Edit file", exact: true }).click();
	const cancel = button("Cancel");
	await expect(cancel).toBeVisible();
	const transcript = crumbs.getByRole("link", { name: "View transcript for Archived research agent" });
	const controls = [file, transcript, cancel, button("Save"), button("Download: archived-report.md"), button("Maximize")];
	let right = 0;
	for (const control of controls) {
		await expect(control).toBeInViewport({ ratio: 1 });
		const box = await control.boundingBox();
		assert.ok(box && box.width > 0 && box.x >= right, `Overlapping artifact control: ${control}`);
		right = box.x + box.width;
	}
	assert.ok(await crumbs.evaluate(nav => nav.scrollWidth <= nav.clientWidth));

	await button("Artifact navigation").click();
	for (const name of ["Artifacts", "Smoke agent", "Archived research agent"]) {
		await expect(page.getByRole("menuitem", { name, exact: true })).toBeVisible();
	}
	await page.keyboard.press("Escape");
	await cancel.click();
	await handle.dblclick();
}
