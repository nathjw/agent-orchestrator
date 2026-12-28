import { MAX_ATTACHMENTS } from "../hooks/useFileAttachments";
import { baseName } from "./workflow-ports";
import { inputType, isRecord, type Value } from "./workflow-session";

export const inputListLimit = (type: string) => type === "Artifact[]" ? MAX_ATTACHMENTS : 32;

// Only edit shapes we can round-trip. Leave unknown and invalid imports to YAML
// and host validation, including objects that mix an enum with a descriptor.
export function editableInput(value: Value, types: string[]) {
	if (isRecord(value) && Array.isArray(value.enum)) {
		return Object.keys(value).length === 1 && value.enum.every(option => typeof option === "string");
	}
	const type = inputType(value);
	if (typeof type !== "string") return false;
	const base = baseName(type);
	if (!types.includes(base) || !/^\??(\[\]\??)*$/.test(type.slice(base.length))) return false;
	if (!isRecord(value)) return true;
	if (type.endsWith("?")) return false;
	return Object.keys(value).every(key => {
		if (key === "type") return true;
		if (key === "nonBlank") return type === "Text" && value.nonBlank === true;
		const n = value.minItems;
		return key === "minItems" && type.endsWith("[]") && typeof n === "number" &&
			Number.isInteger(n) && n >= 0 && n <= inputListLimit(type);
	});
}

// TypeChoice supplies a bare type. Only a confirmed removal may replace
// a constrained descriptor with that shorthand.
export function inputTransition(value: Value, type: Value): { next: Value; removal?: string } {
	if (type === inputType(value)) return { next: value };
	if (!isRecord(value) || Array.isArray(value.enum)) return { next: type };
	if (value.nonBlank === true) {
		return { next: type, removal: "turns off “Can’t be blank”. Only required Text supports this rule." };
	}
	if (typeof value.minItems === "number") {
		const minimum = value.minItems;
		const reason = typeof type !== "string" || !type.endsWith("[]")
			? "Only required lists support a minimum."
			: minimum > inputListLimit(type) ? "A file list accepts up to " + MAX_ATTACHMENTS + " files." : "";
		if (reason) return { next: type, removal: "removes the minimum of " + minimum + ". " + reason };
	}
	return { next: typeof type === "string" && !type.endsWith("?") ? { ...value, type } : type };
}
