import assert from "node:assert/strict";

const drivers = new WeakMap();
export async function touchDriver(page) {
	if (!drivers.has(page)) drivers.set(page, page.context().newCDPSession(page));
	const session = await drivers.get(page);
	return async (type, ...points) => session.send("Input.dispatchTouchEvent", {
		type: "touch" + type, touchPoints: points.map(([x, y], id) => ({ x, y, id })),
	});
}

// Drag on the real scroll surface. Keep native controls and the Android
// back-gesture gutters out of the start point.
export async function pull(page, name, armed) {
	const action = page.getByRole("button", { name: "Refresh " + name, exact: true });
	await action.waitFor({ state: "attached" });
	const point = await action.evaluate(async el => {
		const pane = el.parentElement;
		pane.scrollTop = 0;
		for (const child of pane.querySelectorAll(".reading")) child.scrollTop = 0;
		await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
		const box = pane.getBoundingClientRect();
		for (let y = Math.max(box.y, 0) + 34; y < Math.min(box.bottom, innerHeight - 105); y += 12) {
			for (const x of [box.x + box.width / 2, box.x + 26, box.right - 26, box.x + 6]) {
				const node = document.elementFromPoint(x, y);
				if (pane.contains(node) && !node.closest("textarea,select,input,label,.attachments,.request,pre,code,.earlier")) return [x, y];
			}
		}
	});
	assert.ok(point, "Missing drag area for " + name);
	const [x, y] = point;
	const touch = await touchDriver(page);
	await touch("Start", point);
	for (const offset of [12, 33, 62, 98]) await touch("Move", [x, y + offset]);
	try {
		assert.equal(await action.getAttribute("data-pull"), "ready", name + " pull did not arm");
		await armed?.();
	} finally { await touch("End"); }
}
