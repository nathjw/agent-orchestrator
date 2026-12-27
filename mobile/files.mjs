import assert from "node:assert/strict";

// Real production screens, synthetic paired replies. Never issue a host write.
export async function checkFiles({ page, button, before, capture, back, cover, unfold }) {
	await button(/River Atlas/).press("Enter");
	await button(/Survey creek/).click();
	if (!before) await button(/^Choose view/).click();
	await button("Results").click();
	await page.getByText(/Field report.md/).waitFor();
	if (before) {
		await capture("files-before-cover");
		await unfold();
		await capture("files-before-expanded");
		return;
	}
	await button(/Field report.md/).click();
	const viewer = page.getByRole("dialog", { name: "File preview" });
	const contents = viewer.getByRole("region", { name: "File contents" });
	await contents.getByText(/Revision 3/).waitFor();
	await capture("files-cover");
	await unfold();
	await capture("files-expanded");
	await viewer.getByRole("combobox").selectOption("2");
	await contents.getByText(/Revision 2/).waitFor();
	await button("Zoom in").click();
	await contents.evaluate(el => { el.scrollTop = 1100; });
	await page.waitForFunction(() => sessionStorage.getItem("view").includes("line-"));
	const anchor = () => contents.evaluate(el => {
		const y = el.getBoundingClientRect().top;
		return [...el.querySelectorAll("[data-anchor]")].find(row => row.getBoundingClientRect().bottom > y)?.dataset.anchor;
	});
	const line = await anchor();
	assert.ok(line && line !== "line-0");
	await page.reload();
	await contents.getByText(/Revision 2/).waitFor();
	assert.equal(await anchor(), line);
	await cover();
	await page.waitForFunction(() => document.querySelector(".reader .reading").scrollTop > 0);
	await back();
	if (!before) await button(/^Choose view/).click();
	await button("Chat").click();
	const editor = page.getByRole("textbox", { name: before ? "Message" : /^Message / });
	// Home alone starts at the last visual line when the reply wraps.
	await page.setViewportSize({ width: 320, height: 758 });
	await editor.fill("Please compare both crossings.");
	await editor.press("Control+Home");
	await editor.press("ArrowRight");
	await editor.press("Shift+ArrowRight");
	const selection = () => editor.evaluate(el => [el.value, el.selectionStart, el.selectionEnd]);
	assert.deepEqual(await selection(), ["Please compare both crossings.", 1, 2]);
	await cover();
	await button("Attach files").press("Enter");
	await button(/2 files/).click();
	const opener = button(/Preview Field report/);
	await opener.waitFor();
	await back();
	await button("Send message").scrollIntoViewIfNeeded();
	await capture("chat-cover");
	await unfold();
	await capture("chat-expanded");
	await button(/2 files/).click();
	await opener.press("Enter");
	await contents.waitFor();
	await page.evaluate(() => {
		window.aoWindow = { scale: 1.5, ime: true };
		window.dispatchEvent(new Event("ao-window"));
	});
	await cover();
	await back();
	assert.deepEqual(await selection(), ["Please compare both crossings.", 1, 2]);
	assert.equal(await opener.evaluate(el => el === document.activeElement), true);
	await page.keyboard.press("Tab");
	assert.equal(await button(/Remove Field report/).evaluate(el => el === document.activeElement), true);
	await page.keyboard.press("Enter");
	assert.equal(await opener.count(), 0);
	await page.evaluate(() => {
		window.aoWindow = { scale: 1, ime: false };
		window.dispatchEvent(new Event("ao-window"));
	});
	await back();
	await back();
	await button("New task").click();
	await page.getByLabel("Brief", { exact: true }).fill("Check both crossings against the survey.");
	await button("Attach files").click();
	await opener.waitFor();
	await capture("launch-cover");
	if (!before) {
		await opener.click();
		await contents.getByText(/Revision 3/).waitFor();
		await page.reload();
		await contents.getByText(/Revision 3/).waitFor();
		assert.ok(await contents.evaluate(el => {
			const rect = el.getBoundingClientRect();
			return el.contains(document.elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2));
		}), "Restored file preview must be above the editor");
		await back();
		await viewer.waitFor({ state: "detached" });
		const brief = page.getByRole("textbox", { name: "Brief", exact: true });
		await brief.click();
		assert.equal(await brief.inputValue(), "Check both crossings against the survey.");
	}
	await button(before ? "Close" : "Close New task").click();
	if (!before) await button("Menu").click();
	await button("Queue").click();
	await button(before ? "New draft" : "New work item").click();
	await page.getByLabel("Title", { exact: true }).fill("Verify trail access");
	await page.getByLabel("Brief", { exact: true }).fill("Read the field report and check the latest route.");
	await button("Attach files").click();
	await opener.waitFor();
	await unfold();
	await button("Save draft").scrollIntoViewIfNeeded();
	await capture("queue-expanded");
	assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
	console.log("Version pinning, recreation, file picker, text scale, focus, Back and fold checks passed");
}
