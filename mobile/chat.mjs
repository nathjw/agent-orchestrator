import assert from "node:assert/strict";

// Installed in an isolated browser frame, with no real native or network calls.
export function chatHost() {
	const messages = Array.from({ length: 180 }, (_, i) => ({
		kind: "message", id: "m" + i, sequence: i + 1, role: i % 2 ? "assistant" : "user",
		origin: i % 2 ? "provider" : "human", text: i % 2 ?
			"Waypoint **" + i + "** follows the ridgeline. Keep the original track and verify the next footbridge." :
			"Please review section " + i + " of the track.", revision: 1,
	}));
	const settled = { id: "crossing", state: "completed", requestedAt: "2026-01-01T10:00:00Z" };
	messages.at(-4).text = "Which crossing is safest after rain?";
	messages.at(-3).turnId = settled.id;
	messages.at(-2).text = "Is the detour marked?";
	Object.assign(messages.at(-1), { turnId: "active", streaming: true, text: "Checking the signs…" });
	messages.at(-3).text = "The **northern footbridge** is open. The lower ford is still underwater.\n\n" +
		"```ts\nconst route = crossings.filter(point => point.status === 'open');\n```\n" +
		"[Read the field report](ao://sessions/lab-0/river-200/artifacts/Field%20report.md)";
	const writes = [];
	let turn = { id: "active", state: "running", requestedAt: "2026-01-01T10:01:00Z" };
	window.chatWrites = writes;
	window.burst = () => {
		const last = messages.at(-1);
		for (let n = 0; n < 100; n++) {
			last.revision++;
			last.text += " " + n;
		}
		last.streaming = true;
	};
	window.chatReply = (op, args) => {
		if (op === "getSessionConversation") {
			const before = args.beforeSequence ? args.beforeSequence - 1 : messages.length;
			const page = messages.slice(Math.max(0, before - 12), before);
			return { sessionId: args.sessionId, conversationId: "field", mode: "chat", turns: [settled, turn],
				capabilities: ["steer"], controller: turn.state === "running" ? "busy" : "ready",
				messages: page, activities: [], oldestSequence: page[0].sequence, latestSequence: messages.length,
				hasMoreBefore: page[0].sequence > 1 };
		}
		if (op === "stageSessionAttachments")
			return { sessionId: args.scope.owner, paths: args.ids.map(id => ".ao/attachments/attachment-" + id + ".md") };
		writes.push({ op, args });
		if (op === "sendSessionConversationMessage") {
			const quote = args.excerpts[0];
			const source = messages.find(m => m.id === quote.messageId);
			if (source.streaming || source.turnId !== settled.id || source.revision !== quote.revision ||
				!source.text.includes(quote.text)) throw new Error("Stale excerpt");
			if (messages.some(m => m.clientMessageId === args.clientMessageId)) return { duplicate: true };
			messages.push({ kind: "message", id: "accepted", role: "user", origin: "human", revision: 1,
				sequence: messages.length + 1, ...args });
			return { duplicate: false, state: "running" };
		}
		if (op === "interruptSessionConversationTurn") {
			messages.at(-1).streaming = false;
			turn = { ...turn, state: "interrupted" };
			return {};
		}
		throw new Error("Unexpected write");
	};
}

export async function checkChat({ page, button, before, capture, back, cover, unfold }) {
	await button(/River Atlas/).click();
	await button(/Survey creek/).tap();
	await page.getByRole("region", { name: "Conversation" }).getByText("Checking the signs…").waitFor();
	const editor = page.getByRole("textbox", { name: "Message", exact: true });
	await editor.fill("Use the bridge and keep the ford marked closed.");
	if (before) {
		await capture("before-compact");
		await unfold();
		await capture("before-expanded");
		return;
	}
	const pane = page.getByRole("region", { name: "Conversation" });
	const anchor = () => pane.evaluate(el => {
		const top = el.getBoundingClientRect().top;
		const row = [...el.querySelectorAll("[data-anchor]")].find(r => r.getBoundingClientRect().bottom > top);
		return [row.dataset.anchor, Math.round(row.getBoundingClientRect().top - top)];
	});
	const pre = pane.locator("pre");
	assert.ok(await pre.evaluate(el => el.scrollWidth > el.clientWidth));
	await capture("chat-compact");
	await unfold();
	await button("Read the field report").click();
	await page.locator(".companion").getByText(/Revision 3/).waitFor();
	await editor.focus();
	await capture("chat-expanded");
	await back();
	await cover();
	await page.waitForFunction(() => !document.querySelector(".dual"));
	await pane.evaluate(el => { el.scrollTop = 0; });
	await button(/Latest/).waitFor();
	const initial = await anchor();
	await button("Earlier messages").click();
	await pane.locator('[data-anchor="m156"]').waitFor();
	// The preceding reply can now fill the space occupied by the paging button.
	assert.equal(await pane.locator('[data-anchor="' + initial[0] + '"]').evaluate(el =>
		Math.round(el.getBoundingClientRect().top - el.closest(".reading").getBoundingClientRect().top)), initial[1]);
	// Load enough real rows to exercise reflow and restoration across many pages.
	for (let oldest = 144; oldest >= 48; oldest -= 12) {
		await button("Earlier messages").click();
		await pane.locator('[data-anchor="m' + oldest + '"]').waitFor();
	}
	await pane.evaluate(el => { el.scrollTop = 350; });
	await editor.focus();
	await editor.evaluate(el => el.setSelectionRange(4, 10));
	await page.evaluate(() => window.burst());
	const position = await anchor();
	await pane.getByText(/97 98 99/).waitFor();
	assert.deepEqual(await anchor(), position);
	await unfold();
	await cover();
	assert.deepEqual(await editor.evaluate(el => [el === document.activeElement, el.selectionStart, el.selectionEnd]), [true, 4, 10]);
	await page.reload();
	await pane.locator('[data-anchor="m48"]').waitFor();
	assert.deepEqual(await anchor(), position);
	await button(/^Choose view/).tap();
	await button("Summary").tap();
	await page.getByText("Interface").waitFor();
	await button(/^Choose view/).tap();
	await button("Chat").tap();
	await pane.locator('[data-anchor="m48"]').waitFor();
	assert.deepEqual(await anchor(), position);
	assert.equal(await editor.inputValue(), "Use the bridge and keep the ford marked closed.");
	await button(/Latest/).click();
	const quote = pane.locator('[data-anchor="m177"]').getByText("Quote");
	await page.evaluate(() => window.getSelection().removeAllRanges());
	await quote.click();
	assert.equal((await page.locator(".quoted blockquote").textContent()).replace(/\s+/g, " "),
		"The northern footbridge is open. The lower ford is still underwater. " +
		"const route = crossings.filter(point => point.status === 'open'); Read the field report");
	await button("Remove quote").click();
	await pane.getByText("northern footbridge", { exact: true }).evaluate(el => {
		const range = new Range();
		range.selectNodeContents(el);
		window.getSelection().removeAllRanges();
		window.getSelection().addRange(range);
	});
	const activeQuote = pane.locator('[data-anchor="m179"]').getByText("Quote");
	assert.equal(await activeQuote.count(), 0);
	await quote.click();
	assert.equal(await page.locator(".quoted blockquote").textContent(), "northern footbridge");
	await button("Attach files").click();
	await button(/Preview Field report/).waitFor();
	await unfold();
	await page.evaluate(() => {
		window.aoWindow = { scale: 1.4, ime: true };
		window.dispatchEvent(new Event("ao-window"));
	});
	await cover();
	assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
	await page.evaluate(() => {
		window.aoWindow = { scale: 1, ime: false };
		window.dispatchEvent(new Event("ao-window"));
	});
	await button("Interrupt").click();
	await back();
	assert.equal(await page.evaluate(() => window.chatWrites.length), 0);
	await button("Interrupt").click();
	await page.getByRole("dialog").getByRole("button", { name: "Interrupt", exact: true }).click();
	await button("Send message").waitFor();
	assert.equal(await activeQuote.count(), 0);
	await button("Send message").click();
	await pane.locator('[data-anchor="accepted"]').waitFor();
	const writes = await page.evaluate(() => window.chatWrites);
	assert.deepEqual(writes.map(x => x.op), ["interruptSessionConversationTurn", "sendSessionConversationMessage"]);
	assert.deepEqual(writes[1].args.excerpts, [{ conversationId: "field", messageId: "m177", revision: 1, text: "northern footbridge" }]);
	assert.match(writes[1].args.text, /attachment-one.md/);
	assert.equal(await editor.inputValue(), "");
	console.log("Paged chat, live revisions, anchor, fold, selection, evidence, interrupt, quote and attached send passed");
}
