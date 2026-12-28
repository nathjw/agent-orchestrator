import { expect, it } from "vitest";
import { taskInputSummary, taskRequirements } from "./workflow-inputs";

const question = { type: "Text", nonBlank: true };
const documents = { type: "Artifact[]" };
const entry = { taskType: "planning", requirements: { question, documents } };

it("distinguishes shorthand from a declared zero without consulting names", () => {
	expect(taskInputSummary(entry)).toBe("List of files · Question required");
	expect(taskInputSummary({ ...entry, requirements: { topic: question, supplied: { ...documents, minItems: 0 } } }))
		.toBe("Files optional · Question required");
	expect(taskInputSummary({ ...entry, requirements: { question, documents: { ...documents, minItems: 2 } } }))
		.toBe("At least 2 files required · Question required");
});

it.each([undefined, {}, { question }, { documents }, { question, documents, second: documents },
	{ question, documents, extra: { type: "Bool" } }, { question, documents: null },
	...[null, false, "0", -1, 0.5, 9].map(minItems => ({ question, documents: { ...documents, minItems } })),
])("does not infer optionality from incomplete or invalid metadata %j", requirements => {
	const malformed = { ...entry, requirements } as typeof entry;
	expect(taskRequirements(malformed)).toBeUndefined();
	expect(taskInputSummary(malformed)).toBe("File requirements unavailable");
});
