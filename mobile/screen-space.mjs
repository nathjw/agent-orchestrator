import assert from "node:assert/strict";

export async function settle(page) {
	await page.evaluate(async () => {
		await document.fonts.ready;
		await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
	});
}

export async function selectTaskView(button, tab) {
	const rail = button("Open " + tab + " view");
	const title = button(/^Choose view/);
	await rail.or(title).first().waitFor();
	if (await rail.isVisible()) return rail.tap();
	await title.tap();
	await button(tab).tap();
}

export async function checkHeaderProgress(page, label) {
	const status = page.getByRole("status").filter({ hasText: label });
	await status.waitFor();
	const layout = await status.evaluate(el => {
		const bar = el.closest("header, .bar").getBoundingClientRect();
		const text = el.lastElementChild.getBoundingClientRect();
		if (el.closest(".task-caption")) {
			const line = getComputedStyle(el.closest("header"), "::after");
			return { offset: 0, fits: !el.querySelector(".chat-lattice") && line.height === "2px" &&
				text.top >= bar.top && text.bottom <= bar.bottom && text.width > 0 };
		}
		const icon = el.querySelector(".chat-lattice").getBoundingClientRect();
		return { offset: Math.abs(icon.y + icon.height / 2 - text.y - text.height / 2),
			fits: icon.top >= bar.top && icon.bottom <= bar.bottom && icon.right < text.left && text.width > 0 };
	});
	assert.ok(layout.fits && layout.offset <= 1, JSON.stringify(layout));
}

// System fonts vary across Android and Linux. Require one line when the
// formatted text fits, and a complete second line only when it needs one.
export async function checkTextFit(locator, minWidth) {
	const metrics = await locator.evaluate(el => {
		const { width, height } = el.getBoundingClientRect();
		const line = parseFloat(getComputedStyle(el).lineHeight);
		const clipped = el.scrollHeight > el.clientHeight || el.scrollWidth > el.clientWidth;
		const copy = el.cloneNode(true);
		Object.assign(copy.style, { position: "fixed", visibility: "hidden", width: "max-content" });
		el.after(copy);
		const natural = copy.getBoundingClientRect().width;
		copy.remove();
		return { width, natural, height, line, clipped };
	});
	const { width, natural, height, line, clipped } = metrics;
	const lines = natural <= width ? 1 : 2;
	assert.ok(width >= minWidth && !clipped && Math.abs(height - line * lines) < 1, JSON.stringify(metrics));
	return lines;
}

// WebView 124 can crash when showModal runs inside a size container.
export async function checkDialogAncestors(dialog) {
	assert.ok(await dialog.evaluate(node => {
		for (let el = node.parentElement; el; el = el.parentElement) {
			if (getComputedStyle(el).containerType !== "normal") return false;
		}
		return true;
	}), "Dialog must open outside size containers");
}

// The WebView is already inset by WindowGeometry. Work in CSS pixels, inside
// the viewport and every clipping ancestor's client box. Never sum panes.
async function inspect(el, { label, marker }) {
	const identity = el.closest("[data-anchor]")?.dataset.anchor;
	await document.fonts.ready;
	await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
	if (!el.isConnected || identity !== el.closest("[data-anchor]")?.dataset.anchor) throw new Error("Screen changed during measurement");
	const shown = node => node.checkVisibility({ opacityProperty: true, visibilityProperty: true });
	const hit = (node, x, y) => node.contains(document.elementFromPoint(x, y));
	const exposed = (node, { left, right, top, bottom }) => shown(node) && right > left && bottom > top &&
		[left + 4, (left + right) / 2, right - 4].every(x =>
			[top + 4, (top + bottom) / 2, bottom - 4].every(y => hit(node, x, y))) &&
		[top + 2, bottom - 2].every(y => hit(node, (left + right) / 2, y));
	const rect = el.getBoundingClientRect();
	let { top, bottom, left, right } = rect;
	for (let p = el.parentElement; p && p !== document.body; p = p.parentElement) {
		const style = getComputedStyle(p);
		const box = p.getBoundingClientRect();
		if (style.overflowY !== "visible") {
			top = Math.max(top, box.top + p.clientTop);
			bottom = Math.min(bottom, box.top + p.clientTop + p.clientHeight);
		}
		if (style.overflowX !== "visible") {
			left = Math.max(left, box.left + p.clientLeft);
			right = Math.min(right, box.left + p.clientLeft + p.clientWidth);
		}
		if (p.matches(":modal")) break;
	}
	top = Math.max(0, top);
	left = Math.max(0, left);
	bottom = Math.min(innerHeight, bottom);
	right = Math.min(innerWidth, right);
	const editor = label === "Editor";
	const scope = editor ? el.closest("dialog") : document;
	const bars = [...scope.querySelectorAll(editor ? ".sheet-content > .bar" : "header")];
	const controls = [...scope.querySelectorAll(editor ? ".sheet-content > .bar button, .sheet-content > .actions button" : "header button")];
	const touch = controls.length >= (label === "Inbox" ? 2 : 3) && controls.every(button => {
		const r = button.getBoundingClientRect();
		if (r.width < 48 || r.height < 48 || !shown(button)) return false;
		// The editor actions have rounded corners. Probe the four sides.
		return editor ? [r.left + 2, r.right - 2].every(x => hit(button, x, r.top + r.height / 2)) &&
			[r.top + 2, r.bottom - 2].every(y => hit(button, r.left + r.width / 2, y)) :
			[r.left + 2, r.right - 2].every(x => [r.top + 2, r.bottom - 2].every(y => hit(button, x, y)));
	});
	// Reject even a partial overlay between edge probes. Include fixed
	// descendants (a floating action can itself belong to the transcript).
	let overlaps = 0;
	for (const node of scope.querySelectorAll("*")) {
		if (node.contains(el) || !["fixed", "sticky", "absolute"].includes(getComputedStyle(node).position)) continue;
		const r = node.getBoundingClientRect();
		const x = Math.max(left, r.left), y = Math.max(top, r.top);
		const w = Math.min(right, r.right) - x, h = Math.min(bottom, r.bottom) - y;
		if (w <= 1 || h <= 1 || !shown(node) || !hit(node, x + w / 2, y + h / 2)) continue;
		// Keep the larger contiguous unobstructed band for baseline reports.
		// Any overlay fails the current build even if that band is tall enough.
		overlaps++;
		if (y - top >= bottom - (y + h)) bottom = y;
		else top = y + h;
	}
	const content = marker ? el.querySelector(marker) : el;
	const range = new Range();
	if (content) range.selectNodeContents(content);
	const line = range.getClientRects()[0];
	const unscaled = node => {
		for (let p = node; p; p = p.parentElement) {
			const style = getComputedStyle(p);
			if (Number(style.zoom) !== 1 || style.scale !== "none" ||
				style.transform !== "none" && new DOMMatrix(style.transform).a !== 1) return false;
		}
		return true;
	};
	const font = node => node ? parseFloat(getComputedStyle(node).fontSize) : 0;
	return {
		window: [innerWidth, innerHeight], header: bars[0]?.offsetHeight ?? 0, headers: bars.length,
		extra: scope.querySelectorAll(".frame > nav, footer, .primary > .bar, .primary > .tabs, .master > .tabs, nav[aria-label=Main]").length,
		touch, overlaps, y: label === "Brief" ? range.getClientRects()[0]?.top : rect.top,
		actionable: el.matches("button:enabled") && !el.closest('[aria-disabled="true" i], [inert]'),
		left, width: right - left, visible: Math.max(0, bottom - top),
		edges: exposed(el, { left, right, top, bottom }),
		font: font(content), unscaled: unscaled(content), title: font(bars[0]?.querySelector("strong, h2")),
		text: editor ? !el.readOnly && !el.disabled && el.value.length > 0 :
			!!line && line.top >= top && line.bottom <= bottom && !!content.innerText.trim() && exposed(content, line),
	};
}

export async function measure(label, locator, before = false, marker) {
	const m = await locator.evaluate(inspect, { label, marker });
	const [width, height] = m.window;
	const row = ["Tasks", "Inbox", "Queue", "Single", "Projects"].includes(label);
	const min = { Chat: height === 457 ? .7 : .8, Reconnecting: .75, Completed: .9, Editor: .4 }[label];
	const max = { Tasks: 96, Inbox: 96, Queue: 120, Single: 120, Brief: 165 }[label];
	console.log(label, JSON.stringify(m));
	if (!before) {
		assert.equal(m.headers, 1);
		assert.ok(m.header >= 48 && m.header <= 56);
		assert.equal(m.extra, 0);
		assert.ok(m.touch && m.edges && !m.overlaps);
		assert.ok(m.title >= 16 && m.unscaled);
		if (marker || label === "Editor") {
			assert.ok(m.text);
			assert.ok(m.font >= (row ? 15 : 16));
		}
		if (max) assert.ok(m.y >= m.header && m.y <= max);
		if (row) {
			assert.ok(m.actionable, label + " first row must be an enabled button");
			assert.ok(m.visible >= 48 && m.width >= 48);
		}
		if (min) assert.ok(m.visible >= height * min);
		if (label === "Chat") assert.equal(m.y, m.header);
		if (label === "Completed") assert.equal(m.y, m.header);
		if (["Chat", "Completed", "Reconnecting"].includes(label)) {
			const rail = await locator.page().evaluate(() => document.querySelector(".task-rail")?.offsetWidth ?? 0);
			assert.ok(rail <= 64);
			assert.equal(m.left, rail);
			assert.equal(m.width, width - rail);
		}
	}
	return { header: m.header, y: m.y, width: m.width, visible: m.visible, font: m.font,
		obstructions: m.overlaps, minHeight: min && Math.ceil(min * height), maxY: max };
}

// Check before tapping. Playwright would otherwise scroll a hidden action into view.
export async function reach(...targets) {
	for (const target of targets) {
		assert.ok(await target.evaluate(el => {
			const r = el.getBoundingClientRect();
			const x = r.left + r.width / 2, y = r.top + r.height / 2;
			const hinge = window.aoWindow?.hinge;
			if (hinge && (hinge.vertical ? r.left < hinge.end && r.right > hinge.start :
				r.top < hinge.end && r.bottom > hinge.start)) return false;
			return el.checkVisibility({ opacityProperty: true, visibilityProperty: true }) &&
				r.width >= 48 && r.height >= 48 && [[x, y], [r.left + 2, y], [r.right - 2, y], [x, r.top + 2], [x, r.bottom - 2]]
					.every(([left, top]) => el.contains(document.elementFromPoint(left, top)));
		}), String(target));
	}
}

export async function checkChatEdge(pane, visible) {
	const edge = await pane.evaluate(el => {
		const thread = el.parentElement;
		const style = getComputedStyle(thread, "::after");
		if (style.content === "none" || style.visibility === "hidden") return null;
		const bounds = () => [el.scrollTop, el.scrollHeight, ...Array.from(thread.parentElement.querySelectorAll(
			".thread, .reading, .latest, .chat-work, .reply, .queued-replies"), node => node.getBoundingClientRect().toJSON())];
		const painted = bounds();
		const sheet = document.styleSheets[0];
		const off = sheet.insertRule(".thread::after { content: none !important }");
		const plain = bounds();
		sheet.deleteRule(off);
		const rect = el.getBoundingClientRect();
		return { painted, plain, position: style.position, pointer: style.pointerEvents, image: style.backgroundImage,
			bottom: thread.getBoundingClientRect().bottom - parseFloat(style.bottom), end: rect.bottom,
			width: parseFloat(style.width), paneWidth: rect.width, height: parseFloat(style.height),
			expected: Math.min(rect.height * .1, Math.max(18, Math.min(innerHeight * .045, 34))) };
	});
	if (!visible) return assert.equal(edge, null);
	assert.ok(edge, "Expected the live conversation fade");
	assert.deepEqual(edge.painted, edge.plain);
	assert.equal(edge.position, "absolute");
	assert.equal(edge.pointer, "none");
	assert.match(edge.image, /linear-gradient\(.*29%.*68%/);
	assert.equal(edge.bottom, edge.end);
	assert.ok(Math.abs(edge.width - edge.paneWidth) < .1 && Math.abs(edge.height - edge.expected) < .1);
}

// An intentional overlay in history only. Keep measure() strict at the live edge.
export async function checkJump(page, pane, button, before = false, capture) {
	await settle(page);
	const jump = button(before ? /Latest/i : "Jump to latest");
	const reading = await pane.boundingBox();
	const gap = () => pane.evaluate(el => el.scrollHeight - el.clientHeight - el.scrollTop);
	const workHeight = () => pane.evaluate(el => el.closest(".chat")?.querySelector(":scope > .chat-work")?.offsetHeight ?? 0);
	const initialWork = await workHeight();
	assert.ok(await gap() < 2 && !await jump.isVisible());
	await page.mouse.move(reading.x + reading.width / 2, reading.y + reading.height / 2);
	await page.mouse.wheel(0, -360);
	await jump.waitFor();
	await settle(page);
	const box = await jump.boundingBox();
	const away = await pane.boundingBox();
	console.log("Catch up", JSON.stringify({ reading, away, box }));
	if (!before) {
		assert.ok(await gap() > 100);
		assert.equal(await workHeight(), initialWork);
		assert.deepEqual(away, reading);
		assert.equal(await jump.innerText(), "");
		await reach(jump);
		assert.equal(box.width, 48);
		assert.equal(box.height, 48);
		assert.ok(Math.abs(box.x + 24 - reading.x - reading.width / 2) < 1);
		const inset = away.y + away.height - box.y - box.height;
		assert.ok(box.y >= reading.y && inset >= 0 && inset <= 8);
	}
	await capture?.();
	await jump.tap();
	await settle(page);
	assert.ok(await gap() < 2 && !await jump.isVisible());
	assert.deepEqual(await pane.boundingBox(), reading);
}

export async function drawer(button) {
	await button("Menu").click();
}
