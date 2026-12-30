import assert from "node:assert/strict";

// The same trusted-frame fixture serves the base and candidate production bundles.
export function updateHost() {
	const hostTime = Date.now();
	const current = { mode: "systemd", hostId: "daemon", installedTag: "v1.8.3", offeredTag: "",
		checkedAt: hostTime - 720000, finishedAt: 0, hostTime, phase: "idle", checkState: "idle",
		automatic: false, autoUpdateWhenIdle: false };
	const offer = { ...current, checkedAt: hostTime, offeredTag: "v1.8.4", forceToken: "first" };
	const pending = { ...offer, requestId: "waiting", phase: "deferred", forceToken: "second",
		waitingSince: hostTime - 1080000, nextIdleRetryAt: hostTime + 40000, idleCheckedAt: hostTime - 20000,
		blockers: ["task-agent", "terminal-live"].map((kind, i) => ({
			kind, sessionId: "river-" + (199 - 2 * i), evaluatedAt: hostTime - 20000,
		})) };
	window.updateLab = {
		other: { handle: "f".repeat(36), label: "Build Mac", address: "https://mac.invalid", status: "STALE" },
		current, offer, pending, state: current, decisions: [], inspections: 0,
		respond(op, args) {
			if (op === "requestDaemonUpdate") {
				this.decisions.push(args);
				if (this.lost === "before") return { failure: "UNCERTAIN" };
				if (args.action === "check") this.state = { ...this.state, checkState: "checking" };
				else this.state = { ...this.state, phase: "preparing", requestId: args.requestId, forced: true, forceToken: undefined };
				if (this.lost === "after") return { failure: "UNCERTAIN" };
			} else if (args.inspect === "1") this.inspections++;
			if (this.unavailable) return { status: 404, body: {} };
			return { status: 200, body: this.state };
		},
	};
}

export async function checkUpdates({ page, button, before, capture, back }) {
	const entry = page.locator(".daemon-entry");
	const sheet = page.locator("dialog:has(.daemon-update)");
	const status = title => sheet.getByRole("status").filter({ hasText: title }).waitFor();
	const decisions = () => page.evaluate(() => window.updateLab.decisions);
	const now = button("Update now");
	async function resize(width, height, scale = 1, hinge = null) {
		await page.setViewportSize({ width, height });
		await page.evaluate(value => {
			window.aoWindow = value;
			window.dispatchEvent(new Event("ao-window"));
			return new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
		}, { scale, ime: false, hinge });
	}
	async function checkFit() {
		assert.ok(await sheet.evaluate(el => [...el.querySelectorAll("button, summary")].every(node => {
			const r = node.getBoundingClientRect();
			return r.height >= 48 && r.width >= 48;
		}) && [...el.querySelectorAll(".sheet-content,.sheet-body,.daemon-update,.actions")]
			.every(node => node.scrollWidth <= node.clientWidth + 1)));
	}
	async function both(name) {
		for (const [width, height] of [[351, 758], [692, 716]]) {
			await resize(width, height);
			if (!before) {
				assert.ok((await entry.boundingBox()).height >= 48);
				if (await sheet.count()) await checkFit();
			}
			await capture("daemon-" + (before ? "before-" : "after-") + name + "-" + width);
		}
	}
	await resize(351, 758);
	await button(/River Atlas/).click();
	await button("Menu").click();
	await button("Settings").click();
	const manage = button(/^Manage hosts/);
	await manage.waitFor();
	if (!before) await entry.filter({ hasText: "v1.8.3 installed" }).waitFor();
	await both("settings");
	if (!before) {
		await entry.tap();
		await status("Up to date");
		assert.deepEqual(await decisions(), []);
		await button("Check for updates").tap();
		await status("Checking for updates");
		const [check] = await decisions();
		assert.deepEqual(Object.keys(check).sort(), ["action", "requestId"]);
		assert.equal(check.action, "check");
		assert.equal(await sheet.locator(".chat-lattice-dot").count(), 16);
		await page.evaluate(() => { window.updateLab.state = window.updateLab.offer; });
		await status("Update available");
		await both("offer");
		await now.tap();
		await button("Cancel").tap();
		await now.tap();
		await back();
		await now.tap();
		await sheet.tap({ position: { x: 2, y: 2 } });
		await status("Update available");
		assert.equal((await decisions()).length, 1);
		await back();
		assert.ok(await entry.evaluate(el => el === document.activeElement));
	}
	await manage.tap();
	await page.getByText("Paired hosts", { exact: true }).waitFor();
	await both("hosts");
	if (before) return;
	await page.evaluate(() => { window.updateLab.state = window.updateLab.pending; });
	await entry.tap();
	await status("Waiting for idle");
	await sheet.locator("summary").tap();
	await page.waitForFunction(() => window.updateLab.inspections === 1);
	await both("waiting");
	const position = await now.boundingBox();
	await page.evaluate(() => { window.unrelated(); window.holdNext("getDaemonUpdate"); });
	await page.waitForFunction(() => window.held.has("getDaemonUpdate"));
	assert.deepEqual(await now.boundingBox(), position);
	await page.evaluate(() => window.held.get("getDaemonUpdate")());
	await button("Keep waiting").tap();
	assert.equal((await decisions()).length, 1);
	await back();
	await entry.waitFor();
	await entry.tap();
	await status("Waiting for idle");
	await now.tap();
	await both("review");
	assert.ok(await sheet.locator("h2").evaluate(el => document.activeElement === el));
	await resize(692, 716, 1, { vertical: true, start: 300, end: 320 });
	assert.ok((await sheet.boundingBox()).x >= 320);
	await button("Cancel confirmation").tap();
	await resize(351, 758);
	await now.tap();
	await page.evaluate(() => window.unrelated());
	await sheet.getByText(/Unsaved work/).waitFor();
	await page.waitForTimeout(450); // Outside the second-tap guard.
	await now.tap();
	await status("Preparing the update");
	const [check, force] = await decisions();
	assert.equal(force.action, "force");
	assert.equal(force.offeredTag, "v1.8.4");
	assert.ok(force.requestId !== check.requestId && force.forceToken === "second" && force.requestId !== "waiting");
	await page.evaluate(() => {
		window.updateLab.state.phase = "switching";
	});
	await status("Restarting the daemon");
	await page.evaluate(() => {
		window.holdNext("listProjects");
		window.savedGeneration = "e".repeat(36);
		window.disconnect();
	});
	await status("Reconnecting");
	assert.equal(await sheet.locator(".chat-lattice-dot").count(), 16);
	await both("reconnect");
	await page.waitForFunction(() => window.held.has("listProjects"), undefined, { timeout: 9000 });
	await page.evaluate(() => {
		const lab = window.updateLab;
		lab.state = { ...lab.current, installedTag: "v1.8.4", lastTag: "v1.8.4", lastResult: "ready",
			finishedAt: lab.current.hostTime, requestId: lab.decisions.at(-1).requestId };
		window.held.get("listProjects")();
	});
	await status("Update verified");
	await both("verified");
	await button("Done").tap();
	await entry.filter({ hasText: "v1.8.4 installed" }).waitFor();
	await manage.tap();
	await entry.filter({ hasText: "v1.8.4 installed" }).waitFor();
	await back();
	await page.getByLabel("Light", { exact: true }).check();
	await page.evaluate(() => {
		window.updateLab.host = { label: "Northern survey and river restoration build host",
			address: "https://" + "very-long-address-".repeat(3) + "lab.invalid:3011" };
		window.updateLab.state = window.updateLab.offer;
		window.dispatchEvent(new Event("ao-network"));
	});
	await entry.filter({ hasText: "v1.8.4 available" }).waitFor();
	await entry.tap();
	await now.tap();
	await capture("daemon-light");
	await page.emulateMedia({ reducedMotion: "reduce" });
	await resize(320, 520, 1.6);
	await checkFit();
	await capture("daemon-light-large");
	await button("Cancel").scrollIntoViewIfNeeded();
	await capture("daemon-light-scroll");
	await resize(260, 620);
	await checkFit();
	await capture("daemon-narrow");
	await back();
	await back();
	assert.equal((await decisions()).length, 2);
	await resize(351, 758);
	await page.getByLabel("Dark", { exact: true }).check();
	await page.evaluate(() => {
		window.updateLab.host = { label: "Linux lab", address: "https://lab.invalid" };
		window.updateLab.state = { ...window.updateLab.offer, checkError: "unavailable" };
		window.dispatchEvent(new Event("ao-network"));
	});
	await manage.filter({ hasText: /Linux lab/ }).waitFor();
	await entry.tap();
	await status("Couldn’t check");
	await sheet.getByText("Last known v1.8.4").waitFor();
	await capture("daemon-check-failed");
	await back();
	await page.evaluate(() => { window.updateLab.state = window.updateLab.offer; });
	await entry.tap();
	await now.tap();
	await now.tap();
	assert.equal((await decisions()).length, 2); // tap-through
	await page.evaluate(() => { window.updateLab.state = { ...window.updateLab.offer, forceToken: "replacement" }; });
	await page.waitForTimeout(450);
	await now.tap();
	await status("The update changed");
	await capture("daemon-changed");
	assert.equal((await decisions()).length, 2);
	for (const stage of ["before", "after"]) {
		await page.evaluate(value => { window.updateLab.lost = value; }, stage);
		await now.tap();
		await page.waitForTimeout(450);
		await now.tap();
		await status("Request unconfirmed");
		await capture("daemon-lost");
		await button("Check status").tap();
		await status(stage === "before" ? "No restart confirmed" : "Preparing the update");
	}
	const writes = await decisions();
	assert.equal(writes.length, 4);
	assert.deepEqual(writes[2], writes[3]);
	assert.equal(writes[2].requestId === writes[1].requestId, false);
	await page.evaluate(() => {
		const lab = window.updateLab;
		lab.state = { ...lab.current, lastResult: "ready", lastTag: "v1.8.4", finishedAt: lab.current.hostTime,
			requestId: lab.decisions.at(-1).requestId };
	});
	await status("Couldn’t verify");
	await capture("daemon-wrong");
	await back();
	await page.evaluate(() => { window.updateLab.state.lastResult = "rolled-back"; });
	await entry.tap();
	await status("Update rolled back");
	await capture("daemon-rollback");
	await back();
	await page.evaluate(() => {
		const lab = window.updateLab;
		lab.lost = undefined;
		lab.state = { ...lab.offer, lastTag: lab.offer.offeredTag, lastResult: "verification-failed",
			checkedAt: lab.current.checkedAt, finishedAt: lab.current.hostTime - 60000 };
	});
	await entry.tap();
	await status("Update failed verification");
	await button("Check again").tap();
	await status("Checking for updates");
	await page.evaluate(() => {
		const lab = window.updateLab;
		lab.state = { ...lab.state, checkState: "idle", checkedAt: lab.current.hostTime, offeredTag: "v1.8.5", forceToken: "new" };
	});
	await status("Update available");
	await sheet.getByText("v1.8.5", { exact: true }).waitFor();
	await sheet.getByText(/v1.8.4 failed verification/).waitFor();
	await checkFit();
	await capture("daemon-newer-check");

	// A different device wins the restart. Recover from a stopped reconnect
	// and show its running version without attributing its result to this phone.
	await page.evaluate(() => { window.updateLab.lost = "before"; });
	await now.tap();
	await page.waitForTimeout(450);
	await now.tap();
	await status("Request unconfirmed");
	await page.evaluate(() => {
		const lab = window.updateLab;
		lab.state = { ...lab.offer, phase: "switching", requestId: "other", forced: true, forceToken: undefined };
	});
	await button("Check status").tap();
	await status("Restarting the daemon");
	await page.evaluate(() => {
		window.updateLab.host.status = "TLS";
		window.dispatchEvent(new Event("ao-network"));
	});
	await status("Reconnect failed");
	await sheet.getByText(/certificate/).waitFor();
	assert.equal(await sheet.locator(".chat-lattice-dot").count(), 0);
	await checkFit();
	await capture("daemon-reconnect-failed");
	await page.evaluate(() => {
		const lab = window.updateLab;
		lab.host.status = "ONLINE";
		window.savedGeneration = "f".repeat(36);
		lab.state = { ...lab.current, installedTag: "v1.8.4", lastTag: "v1.8.4", lastResult: "ready",
			finishedAt: lab.current.hostTime, requestId: "other" };
	});
	await sheet.getByRole("button", { name: "Reconnect" }).tap();
	await status("The update changed");
	await sheet.getByText("The host reports v1.8.4 running.").waitFor();
	assert.equal((await decisions()).length, 6);
	await capture("daemon-competing");
	await back();
	await page.evaluate(() => { window.updateLab.state = { ...window.updateLab.current, mode: "pinned" }; });
	await entry.tap();
	await status("Managed on the host");
	await capture("daemon-pinned");
	assert.equal(await now.count(), 0);
	await back();
	await page.evaluate(() => { window.updateLab.unavailable = true; });
	await entry.tap();
	await status("Updates unavailable");
	await capture("daemon-unavailable");
	assert.equal(await now.count(), 0);
	await back();
	assert.ok(await page.evaluate(() => !sessionStorage.view?.includes("forceToken")));
	console.log("Daemon updates passed at both sizes, through review, Back, a fold and paired reconnect");
}
