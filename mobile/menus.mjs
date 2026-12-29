import assert from "node:assert/strict";
import { reach, settle } from "./screen-space.mjs";

export async function checkMenus({ page, button, before, capture, back }) {
	const focused = async target => assert.ok(await target.evaluate(el => el === document.activeElement), String(target));
	const resize = async (width, height, scale = 1) => {
		await page.setViewportSize({ width, height });
		await page.evaluate(metrics => {
			window.aoWindow = metrics;
			window.dispatchEvent(new Event("ao-window"));
		}, { scale, ime: height < 500 });
		await settle(page);
	};
	const sizes = [[351, 758], [692, 716]];
	async function panel(name, context, dismiss, opener = button(name === "Views" ? /^Choose view/ : name)) {
		if (dismiss === "Escape") await opener.press("Enter");
		else await opener.tap();
		const dialog = page.getByRole("dialog", { name, exact: true });
		const close = dialog.getByRole("button", { name: "Close " + name, exact: true });
		const selection = name === "Views" || name === "Lane options";
		const first = dialog.locator(selection ? ".panel-list strong" : ".panel-list button").first();
		await first.waitFor();
		await settle(page);
		const { width, height } = page.viewportSize();
		const box = await dialog.locator(".sheet-content").boundingBox();
		const row = await first.boundingBox();
		const closeBox = await close.boundingBox();
		const offset = row.y - box.y;
		console.log(context, name, [width, height], { offset, close: [closeBox.width, closeBox.height] });
		await capture(["menus", before ? "before" : "after", context, name, width, height].join("-"));
		if (!before) {
			assert.equal(await dialog.locator(".bar, h2").count(), 0);
			assert.equal(await dialog.getByText(name, { exact: true }).count(), 0);
			assert.ok(offset >= 0 && offset <= 12 && closeBox.y === row.y);
			assert.deepEqual([closeBox.width, closeBox.height], [48, 48]);
			assert.ok(row.x + row.width <= closeBox.x && box.x + box.width - closeBox.x - closeBox.width <= 12);
			assert.ok(await first.evaluate(el => el.scrollWidth <= el.clientWidth && el.scrollHeight <= el.clientHeight));
			await reach(first, close);
			if (name === "Menu") assert.match(await first.innerText(), /River Atlas.*Linux lab.*Verified/s);
			if (name === "Views") assert.equal(await first.innerText(), await opener.locator("strong").innerText());
			if (context === "hosts") assert.equal(await first.innerText(), "Appearance");
			const action = await first.evaluate(el => el.matches("button:enabled:not(.danger)"));
			await focused(action ? first : close);
			if (action) {
				await page.keyboard.press("Shift+Tab");
				await focused(close);
			}
			const next = dialog.locator(".panel-list button:enabled").first();
			if (await next.count()) {
				await page.keyboard.press("Tab");
				await focused(next);
				await page.keyboard.press("Shift+Tab");
				await focused(close);
			}
			if (context === "offline") {
				assert.ok(await first.isDisabled());
				await page.touchscreen.tap(row.x + 12, row.y + 24);
				assert.ok(await dialog.isVisible());
			}
		}
		if (dismiss === "Escape") await page.keyboard.press("Escape");
		else if (dismiss === "Back") await back();
		else if (dismiss === "outside") {
			// Tap over the opposite header button. Only the modal should receive it.
			const left = name === "Menu" ? width - 16 : 20;
			assert.ok(await dialog.evaluate((el, left) => document.elementFromPoint(left, 24) === el, left));
			await page.touchscreen.tap(left, 24);
		} else await close.tap({ position: { x: 3, y: 24 } });
		await dialog.waitFor({ state: "hidden" });
		await focused(opener);
	}

	await page.emulateMedia({ reducedMotion: "reduce" });
	await resize(...sizes[0]);
	await panel("More", "projects", "Escape");
	await button("More").tap();
	await button("Manage hosts").tap();
	await button("Return to workspace").waitFor();
	await panel("More", "hosts", "Close");
	await back();
	await button(/River Atlas/).tap();
	const task = button(/Survey creek crossings/);
	await task.waitFor();
	await panel("Menu", "tasks", "Close");
	await panel("Views", "tasks", "Back");
	assert.equal(await button("More").count(), 0);
	await page.evaluate(() => window.dispatchEvent(new Event("ao-background")));
	await page.getByText(/Last known data/).waitFor();
	assert.equal(await button("More").count(), 0);
	await button("Reconnect").waitFor();
	await page.evaluate(() => window.dispatchEvent(new Event("ao-network")));
	await page.getByText(/Last known data/).waitFor({ state: "hidden" });
	await button("New task").tap();
	const create = page.getByRole("dialog", { name: "New task", exact: true });
	await create.getByRole("heading", { name: "New task" }).waitFor();
	await create.getByText("Checking project settings…").waitFor({ state: "hidden" });
	await panel("More", "create", "Back", create.getByRole("button", { name: "More", exact: true }));
	await back();
	await task.tap();
	const field = page.getByRole("textbox", { name: /^Message / });
	await field.fill("Keep the detour marked");
	await field.press("End");
	await field.press("!");
	const chat = page.getByRole("region", { name: "Conversation" });
	await chat.getByText("Checking the signs…").waitFor();
	for (const size of sizes) {
		await resize(...size);
		await chat.hover();
		await page.mouse.wheel(0, -240);
		await page.waitForFunction(() => {
			const pane = document.querySelector('[aria-label="Conversation"]');
			return pane.scrollTop > 0 && pane.scrollTop + pane.clientHeight < pane.scrollHeight - 100;
		});
		await settle(page);
		const top = await chat.evaluate(el => el.scrollTop);
		await panel("Menu", "task", "outside");
		await panel("Views", "task", "Escape");
		await panel("More", "task", size[0] === 351 ? "Close" : "outside");
		assert.equal(await chat.evaluate(el => el.scrollTop), top);
	}
	await button("More").tap();
	await button("Appearance").tap();
	await page.getByLabel("Light").check();
	await back();
	await field.focus();
	await resize(351, 425, 1.4);
	await panel("More", "ime", "Back");
	await panel("Views", "ime", "Close");
	await button("More").tap();
	await resize(320, 275, 1.4);
	const sheet = page.getByRole("dialog", { name: "More" }).locator(".sheet-body");
	await sheet.hover();
	await page.mouse.wheel(0, 240);
	await page.waitForFunction(() => document.querySelector(".options .sheet-body").scrollTop > 0);
	await resize(692, 457, 1.4);
	await back();
	await focused(button("More"));
	await panel("Menu", "ime", "Close");
	assert.equal(await field.inputValue(), "Keep the detour marked!");
	await resize(...sizes[0]);
	await button("Menu").tap();
	await button("Queue").tap();
	await panel("Lane options", "queue", "Back", button("Build lane options"));
	await button("Work item").tap();
	const editor = page.getByRole("dialog", { name: "New work item" });
	await editor.getByRole("heading", { name: "New work item" }).waitFor();
	const brief = editor.getByRole("textbox", { name: "Brief", exact: true });
	await brief.fill("Check the trail.");
	await panel("More", "editor", "Escape", editor.getByRole("button", { name: "More", exact: true }));
	assert.equal(await brief.inputValue(), "Check the trail.");
	assert.deepEqual(await page.evaluate(() => [window.editorLab.actions, window.editorLab.writes, window.chatWrites]), [[], [], []]);
}
