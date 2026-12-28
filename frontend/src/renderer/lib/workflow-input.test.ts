import { expect, it } from "vitest";
import { editableInput, inputTransition } from "./workflow-input";
import type { Value } from "./workflow-session";

const types = ["Text", "Int", "Artifact", "Row"];

it("preserves the exact required list descriptor, including zero, on compatible edits", () => {
	for (const minItems of [0, 2, 8, 12, 32]) {
		const value = { type: "Text[]", minItems };
		expect(inputTransition(value, "Text[]").next).toBe(value);
		for (const type of ["Int[]", "Row[]", "Text[][]", "Text?[]", ...(minItems <= 8 ? ["Artifact[]"] : [])]) {
			const next = { type, minItems };
			expect(editableInput(next, types)).toBe(true);
			expect(inputTransition(value, type)).toEqual({ next });
			expect(inputTransition(next, "Text[]")).toEqual({ next: value });
		}
	}
	expect(inputTransition("Text[]", "Int[]")).toEqual({ next: "Int[]" });
	expect(inputTransition({ type: "Text[]" }, "Int[]")).toEqual({ next: { type: "Int[]" } });
	expect(inputTransition({ type: "Text" }, "Text?")).toEqual({ next: "Text?" });
});

it("requires explicit removal for optional, scalar, enum and over-limit changes", () => {
	const text = { type: "Text", nonBlank: true };
	const enumeration = { enum: ["option"] };
	expect(inputTransition(text, "Text").next).toBe(text);
	for (const type of ["Int", "Text?", "Text[]", enumeration]) {
		expect(inputTransition(text, type)).toEqual({ next: type, removal: expect.stringContaining("Can’t be blank") });
	}
	for (const type of ["Text", "Text[]?", enumeration]) {
		expect(inputTransition({ type: "Text[]", minItems: 0 }, type)).toEqual({ next: type, removal: expect.stringContaining("minimum of 0") });
	}
	expect(inputTransition({ type: "Row[]", minItems: 9 }, "Artifact[]")).toEqual({
		next: "Artifact[]", removal: expect.stringMatching(/minimum of 9.*8 files/),
	});
	expect(inputTransition(enumeration, "Text")).toEqual({ next: "Text" });
});

it("leaves malformed and unknown inputs to YAML and host validation", () => {
	const invalid: Value[] = [false, ["Text"], "Missing[]", "Text[", { field: "Text" }, { type: "Text?" },
		{ type: "Int", nonBlank: true }, { type: "Text", nonBlank: false }, { type: "Text", extra: true },
		{ enum: ["one"], type: "Text" }, { type: "Missing[]", minItems: 2 }, { type: "Artifact[]", minItems: 9 },
		{ type: "Text[]?", minItems: 1 }, { type: "Text", minItems: 1 },
		...[-1, 33, 1.5, "0"].map(minItems => ({ type: "Text[]", minItems }))];
	for (const input of invalid) expect(editableInput(input, types)).toBe(false);
});
