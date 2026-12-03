import type { ContextMenuParams } from "electron";
import { expect, it } from "vitest";
import { textContextMenu } from "./text-context-menu";

const editFlags: ContextMenuParams["editFlags"] = {
	canUndo: false, canRedo: false, canCut: false, canCopy: true,
	canPaste: false, canDelete: false, canSelectAll: true, canEditRichly: false,
};

it("offers copy and select all for selected read-only text, including whitespace", () => {
	for (const selectionText of ["Selected message", "   "]) {
		expect(textContextMenu({ isEditable: false, selectionText, editFlags })).toEqual([
			{ role: "copy", enabled: true }, { type: "separator" }, { role: "selectAll", enabled: true },
		]);
	}
});

it("does not open an unrelated menu on an empty non-editable surface", () => {
	expect(textContextMenu({ isEditable: false, selectionText: "", editFlags })).toEqual([]);
});

it("offers editing actions for an empty input with availability from Chromium", () => {
	expect(textContextMenu({ isEditable: true, selectionText: "", editFlags: { ...editFlags, canCopy: false, canPaste: true } })).toEqual([
		{ role: "undo", enabled: false }, { role: "redo", enabled: false }, { type: "separator" },
		{ role: "cut", enabled: false }, { role: "copy", enabled: false },
		{ role: "paste", enabled: true }, { role: "pasteAndMatchStyle", enabled: true },
		{ type: "separator" }, { role: "selectAll", enabled: true },
	]);
});

it("honors unavailable copy/cut, including protected password selections", () => {
	const items = textContextMenu({ isEditable: true, selectionText: "secret", editFlags: {
		...editFlags, canUndo: true, canRedo: true, canCopy: false, canCut: false, canSelectAll: false,
	} });
	expect(items.filter(item => item.enabled).map(item => item.role)).toEqual(["undo", "redo"]);
});
