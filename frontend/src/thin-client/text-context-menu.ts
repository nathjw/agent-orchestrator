import type { ContextMenuParams, MenuItemConstructorOptions } from "electron";

/** Native text actions only: application-specific menus remain in the renderer. */
export function textContextMenu({ isEditable, selectionText, editFlags }: Pick<ContextMenuParams, "isEditable" | "selectionText" | "editFlags">): MenuItemConstructorOptions[] {
	if (!isEditable && !selectionText) return [];
	const items: MenuItemConstructorOptions[] = [];
	if (isEditable) {
		items.push(
			{ role: "undo", enabled: editFlags.canUndo },
			{ role: "redo", enabled: editFlags.canRedo },
			{ type: "separator" },
			{ role: "cut", enabled: editFlags.canCut },
		);
	}
	items.push({ role: "copy", enabled: editFlags.canCopy });
	if (isEditable) {
		items.push(
			{ role: "paste", enabled: editFlags.canPaste },
			{ role: "pasteAndMatchStyle", enabled: editFlags.canPaste },
		);
	}
	items.push({ type: "separator" }, { role: "selectAll", enabled: editFlags.canSelectAll });
	return items;
}
