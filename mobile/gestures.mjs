import { pull, touchDriver } from "./pull.mjs";
import assert from "node:assert/strict";

const count = (page, operation) => page.evaluate(op => window.calls.filter(call => call === op).length, operation);

async function pinch(touch, x, y, started) {
	await touch("Start", [x - 28, y], [x + 28, y]);
	await started?.();
	for (const span of [38, 55, 75, 105]) await touch("Move", [x - span, y], [x + span, y]);
	await touch("End");
}

async function checkPull(page, touch, metrics) {
	const tasks = () => count(page, "listSessions");
	const initial = await tasks();
	const pane = page.getByRole("region", { name: "Task list" });
	const action = pane.getByRole("button", { name: "Refresh tasks" });
	async function drag(x, moves, finish = "End") {
		await touch("Start", [x, 155]);
		for (const [dx, dy] of moves) await touch("Move", [x + dx, 155 + dy]);
		await touch(finish);
		assert.equal(await action.getAttribute("data-pull"), null);
	}
	const down = [[0, 22], [0, 98]];
	await pane.evaluate(el => window.getSelection().selectAllChildren(el.querySelector(".task-copy")));
	await drag(130, down);
	await pane.evaluate(() => window.getSelection().removeAllRanges());
	await drag(130, [[0, 25], [0, 60]]);
	await drag(130, [...down, [0, 46], [0, 120]]);
	await drag(130, [[60, 18], [100, 130]]);
	await drag(130, down, "Cancel");
	await drag(8, down);
	await touch("Start", [120, 155]);
	await touch("Move", [120, 255]);
	await page.evaluate(() => window.dispatchEvent(new Event("ao-navigate")));
	await touch("End");
	assert.equal(await action.getAttribute("data-pull"), null);
	await metrics(true);
	await drag(130, down);
	await metrics(false);
	await pinch(touch, 175, 210);
	await touch("Start", [125, 120]);
	await touch("Move", [125, 225]);
	assert.equal(await action.getAttribute("data-pull"), "ready");
	await touch("Start", [125, 225], [210, 225]);
	await touch("End");
	await pane.evaluate(el => { el.scrollTop = 90; });
	assert.ok(await pane.evaluate(el => el.scrollTop > 0));
	await drag(130, down);
	await pane.evaluate(el => { el.scrollTop = 0; });
	assert.equal(await tasks(), initial);
	assert.equal(await page.evaluate(() => visualViewport.scale), 1);
	await page.evaluate(() => {
		window.holdNext("listSessions");
		window.ordered("lab-0");
	});
	await page.waitForFunction(() => window.held.has("listSessions"));
	const overlap = await tasks();
	await pull(page, "tasks");
	await page.keyboard.press("Control+r");
	assert.equal(await tasks(), overlap);
	await page.evaluate(() => window.held.get("listSessions")());
	await page.waitForFunction(() => !document.querySelector("[data-pull]"));
	await page.keyboard.press("F5");
	assert.equal(await tasks(), overlap + 1);
}

async function checkViewer(page, touch, button, size) {
	const stage = page.locator(".image-stage");
	const box = await stage.boundingBox();
	assert.equal(box.width, size.width);
	for (const name of ["Exit full screen", "File actions", "Close survey-inner.png", "Fit image"]) {
		const control = page.getByRole("dialog").getByRole("button", { name, exact: true });
		const rect = await control.boundingBox();
		assert.ok(rect.height >= 48 && rect.width >= 48);
		await page.keyboard.press("Tab");
		assert.ok(await control.evaluate(el => document.activeElement === el), name);
	}
	assert.equal(box.y, 53);
	assert.equal(box.y + box.height, size.height);
	const transform = () => stage.locator("img").evaluate(img => {
		const matrix = new DOMMatrix(getComputedStyle(img).transform);
		return { scale: matrix.a, x: matrix.e, y: matrix.f, viewport: visualViewport.scale };
	});
	const fit = { scale: 1, x: 0, y: 0, viewport: 1 };
	assert.deepEqual(await transform(), fit);
	const mid = size.width / 2, y = size.height / 2;
	await pinch(touch, mid - 30, y);
	const zoom = await transform();
	assert.ok(zoom.scale > 3 && zoom.scale <= 6 && zoom.x > 20);
	assert.equal(zoom.viewport, 1);
	await touch("Start", [mid, y]);
	await touch("Move", [mid - 80, y + 40]);
	await touch("End");
	const pan = await transform();
	assert.equal(pan.scale, zoom.scale);
	assert.ok(pan.x < zoom.x - 50 && pan.y > zoom.y + 20);
	assert.deepEqual(await stage.boundingBox(), box);
	await button("Fit image").click();
	assert.deepEqual(await transform(), fit);
	// Android can publish the same insets after both fingers are down.
	await pinch(touch, mid, y, () => page.evaluate(() => window.dispatchEvent(new Event("ao-window"))));
	const centered = await transform();
	assert.ok(centered.scale > 2 && Math.abs(centered.x) < 5 && centered.viewport === 1);
	await button("Fit image").click();
	await page.touchscreen.tap(mid, y);
	await page.touchscreen.tap(mid, y);
	assert.equal((await transform()).scale, 2);
	await button("Zoom image").focus();
	await page.keyboard.press("0");
	assert.deepEqual(await transform(), fit);
	await button("Fit image").tap();
}

export async function checkGestures({ page, button, before, capture, back, metrics }) {
	await page.emulateMedia({ reducedMotion: "reduce" });
	const sizes = { cover: { width: 351, height: 758 }, inner: { width: 692, height: 716 } };
	const resize = async size => {
		await page.setViewportSize(size);
		await metrics(false);
	};
	await resize(sizes.inner);
	await button(/River Atlas/).click();
	const task = button(/Survey creek/);
	await task.waitFor();
	const touch = await touchDriver(page);
	if (!before) {
		await resize(sizes.cover);
		await checkPull(page, touch, metrics);
	}
	const shot = name => capture((before ? "before-" : "after-") + name);
	for (const [name, size] of Object.entries(sizes)) {
		await resize(size);
		if (before) await button("More").click();
		if (before) await shot("20-" + name);
		else {
			const reads = await count(page, "listSessions");
			const taskHeight = (await task.boundingBox()).height;
			assert.ok(taskHeight >= 48);
			await pull(page, "tasks", async () => {
				const indicator = await page.locator(".pull-action[data-pull] svg").boundingBox();
				assert.equal(indicator.width, 38);
				assert.equal(indicator.x + 19, size.width / 2);
				assert.equal((await task.boundingBox()).height, taskHeight);
				await shot("20-" + name);
			});
			assert.equal(await count(page, "listSessions"), reads + 1);
		}
		if (before) await back();
	}
	await task.click();
	const link = page.getByText("Unfolded", { exact: true });
	await link.waitFor();
	// Use a local raster, sized like an unfolded capture, under a single-use ticket.
	const raster = await page.screenshot();
	const requests = [];
	await page.route("https://appassets.androidplatform.net/preview/**", route => {
		const ticket = route.request().url().split("/").pop();
		assert.ok(!requests.includes(ticket));
		requests.push(ticket);
		return route.fulfill({ headers: { "Cache-Control": "no-store" }, contentType: "image/png", body: raster });
	});
	const draft = page.locator(".reply textarea");
	if (!before) {
		const conversation = await count(page, "getSessionConversation");
		await pinch(touch, 425, 210);
		assert.equal(await page.evaluate(() => visualViewport.scale), 1);
		assert.equal(await count(page, "getSessionConversation"), conversation);
	}
	await link.click();
	const image = page.locator("img.page-image");
	await image.evaluate(img => img.decode());
	if (before) {
		await button("Reading controls").click();
		await page.getByRole("combobox").selectOption("2");
	} else {
		await button("File actions").click();
		await button("Version 2").click();
	}
	await page.waitForFunction(() => document.querySelector("img.page-image")?.src.endsWith("2222"));
	await image.evaluate(img => img.decode());
	for (const [name, size] of Object.entries(sizes)) {
		await resize(size);
		await shot("27-" + name);
		if (!before) {
			const menu = button("Menu");
			assert.equal(await menu.count(), 1);
			assert.match(await menu.getAttribute("aria-description"), /^Inbox · 1 open/);
			assert.equal(await menu.innerText(), "1");
			assert.ok(await button(name === "inner" ? "Back" : "Back to evidence").isVisible());
			await menu.tap();
			const drawer = page.getByRole("dialog", { name: "Menu", exact: true });
			await drawer.locator(".switch img").evaluate(img => img.decode());
			await shot("27-menu-" + name);
			await back();
			await drawer.waitFor({ state: "hidden" });
			assert.ok(await menu.evaluate(el => el === document.activeElement));
			assert.ok(await image.isVisible());
			assert.ok(await image.evaluate(img => img.src.endsWith("2222")));
			await button("More").tap();
			await button("Copy task reference").tap();
			const copy = page.getByRole("dialog", { name: "Copy task reference" });
			await copy.locator("textarea").waitFor();
			if (name === "inner") await resize(sizes.cover);
			await copy.getByRole("button", { name: "Close Copy task reference" }).tap();
			await resize(size);
			assert.ok(await image.evaluate(img => img.src.endsWith("2222")));
			const bounds = await image.boundingBox();
			assert.equal(bounds.y, name === "inner" ? 108 : 106);
			assert.equal(bounds.y + bounds.height, size.height);
			assert.ok(Math.abs(bounds.width - (name === "cover" ? size.width : size.width / 2)) <= 1);
			await button("File actions").tap();
			assert.equal(await button("Version 2").getAttribute("aria-pressed"), "true");
			await button(/Version 3.*Latest/).waitFor();
			await shot("27-actions-" + name);
			await button("File information").tap();
			await page.getByRole("dialog", { name: "File information" }).waitFor();
			await back();
			if (name === "inner") {
				await draft.fill("Inspect the river");
				await draft.press("Home");
				await draft.press("ArrowRight");
				await draft.press("ArrowRight");
				for (let i = 0; i < 6; i++) await draft.press("Shift+ArrowRight");
				assert.deepEqual(await draft.evaluate(el => [el.selectionStart, el.selectionEnd]), [2, 8]);
				await page.locator(".media-preview button").tap();
			} else await button("Expand image").click();
			await page.locator(".image-stage img").waitFor();
			assert.ok(await image.evaluate(img => img.naturalWidth && img.src.endsWith("2222")));
		}
		await shot("28-" + name);
		if (!before) {
			await checkViewer(page, touch, button, size);
			if (name === "inner") {
				for (const dimensions of [sizes.cover, { width: 758, height: 351 }, { width: 320, height: 640 }, size]) {
					await resize(dimensions);
					assert.equal((await image.boundingBox()).width, dimensions.width);
					assert.deepEqual(await draft.evaluate(el => [el.selectionStart, el.selectionEnd]), [2, 8], dimensions.width + "px");
				}
				await page.getByRole("dialog").getByRole("button", { name: "Close survey-inner.png" }).click();
				assert.deepEqual(await draft.evaluate(el => [el.value, el.selectionStart, el.selectionEnd]), ["Inspect the river", 2, 8]);
			} else await back();
			await page.locator(".media-preview img").waitFor();
			assert.ok(await image.evaluate(img => img.src.endsWith("2222") && !img.style.transform));
		}
	}
	if (!before) {
		// The header stays live on the cover even when the preview hides Chat.
		let text = "Inspect the river";
		for (const [size, edit] of [[sizes.cover, " today"], [sizes.inner, " at noon"]]) {
			await resize(size);
			await button("More").tap();
			await button("Expand reply").tap();
			const reply = page.getByRole("dialog", { name: "Write reply" });
			const editor = reply.getByRole("textbox");
			assert.equal(await editor.inputValue(), text);
			await resize(sizes.cover);
			text += edit;
			await editor.fill(text);
			await reply.getByRole("button", { name: "Close Write reply" }).tap();
			assert.equal(await draft.inputValue(), text);
			assert.ok(await image.evaluate(img => img.src.endsWith("2222")));
		}
		for (const command of ["Model & effort", "Approval policy"]) {
			await button("More").tap();
			await button(new RegExp("^" + command)).tap();
			await page.getByRole("dialog", { name: command }).waitFor();
			await back();
		}
		await resize(sizes.inner);
		// Fold with larger type and a separating hinge. Keep the active sheet
		// and the selected image usable without a second native request.
		await page.evaluate(() => {
			document.documentElement.dataset.theme = "light";
			window.aoWindow = { scale: 1.5, ime: false };
			window.dispatchEvent(new Event("ao-window"));
		});
		await button("Expand image").tap();
		const dialog = page.getByRole("dialog", { name: "survey-inner.png" });
		assert.ok(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth));
		await resize({ width: 920, height: 710 });
		await metrics(false, { vertical: true, start: 430, end: 462 });
		assert.equal((await dialog.boundingBox()).x, 462);
		await button("Fit image").tap();
		await back();
		assert.equal(await count(page, "previewVersion"), 2);
		await page.evaluate(() => window.dispatchEvent(new Event("ao-background")));
		await page.getByText(before ? /Last known data/ : /Reconnecting · Drafts only/).waitFor();
		await button("Expand image").tap();
		assert.ok(await image.evaluate(el => el.src.endsWith("2222") && el.naturalWidth > 0));
		await back();
	}
	assert.deepEqual(requests, ["3".repeat(36), "2".repeat(36)]);
}
