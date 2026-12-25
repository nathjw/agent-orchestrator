package workflow

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Exercise both editor repairs against the real nested review and specification contracts.
func TestEditorRepairs(t *testing.T) {
	templates := TemplateCatalogue{}
	for _, item := range IncludedTemplates() {
		templates[item.Ref] = item
	}
	for _, version := range []string{"2", "4"} {
		item := templates["ao.impact-reader@1"]
		item.Ref = "team.impact@" + version
		item.Included = false
		item.Source = strings.Replace(item.Source, "ao.impact-reader@1", item.Ref, 1)
		if version == "4" {
			item.Source = strings.Replace(item.Source, "{brief: Text", "{design: Artifact, brief: Text", 1)
		}
		templates[item.Ref] = item
	}
	load := func(source string) Record {
		d, err := Import(source)
		if err != nil {
			t.Fatal(err)
		}
		return d.Fields
	}
	def := func(fields Record) Definition {
		b, err := yaml.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		return Definition{Ref: fields["id"].(string), Source: string(b), Document: canonical(fields), Revision: 1}
	}
	implementation := load(Implementation)
	implementation["id"] = "team.implementation@1"
	implementation["inputs"].(Record)["plan"] = "Artifact"
	implementation["watch"].([]any)[0] = load(ReviewReplacement())
	panel := load(template("testdata/panel.yaml"))
	independent := load(templates["ao.security-reviewer@1"].Source)
	for _, k := range []string{"apiVersion", "id", "name", "description", "types", "validate"} {
		delete(independent, k)
	}
	panel["agents"].(Record)["security"] = independent
	docs := append(Builtins(), def(implementation), def(panel), def(load(template("testdata/specification.yaml"))))
	AttachTemplates(docs, templates)
	for i := range docs {
		docs[i].Published = true
	}
	calls := map[string]CallContract{}
	for i, d := range docs {
		published, meta, err := CatalogueEntry(d, docs)
		if err != nil {
			t.Fatal(err)
		}
		docs[i] = published
		calls[d.Ref] = meta
	}
	design := load(template("testdata/design.yaml"))
	steps := design["steps"].([]any)
	steps[0].(Record)["parallel"].([]any)[0].(Record)["id"] = "check-impact"
	steps[3].(Record)["call"] = "team.implementation@1"
	steps[3].(Record)["id"] = "implement-with-review"
	steps[4].(Record)["end"].(Record)["result"] = "$implement-with-review.result"
	link := design["agents"].(Record)["impact-reader"].(Record)
	link["template"] = "team.impact@2"
	valid := def(design)
	preview, err := InspectDefinition(valid, docs, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.PanelRoles) != 4 {
		t.Fatal(preview.PanelRoles)
	}
	data := Record{"valid": valid, "preview": preview}
	check := func(key, path string) {
		d := def(design)
		_, err := InspectDefinition(d, docs, "")
		var diag Diagnostic
		if !errors.As(err, &diag) || diag.Path != path || diag.Document != d.Ref || diag.Line == 0 {
			t.Fatalf("%s: %v", key, err)
		}
		data[key] = d
		if diag.Expected != "Artifact" || (key == "wrong" && (diag.Actual != "Text" || diag.Reason != "incompatible")) || (key != "wrong" && diag.Reason != "required") {
			t.Fatalf("%s: %#v", key, diag)
		}
		if key == "impact" && (diag.Agent != "impact-reader" || diag.Step != "check-impact") {
			t.Fatal(diag)
		}
		data[key+"Error"] = Record{"error": "conflict", "code": "WORKFLOW_DIAGNOSTIC", "message": diag.Error(), "details": diag.Details()}
	}
	link["template"] = "team.impact@4"
	check("impact", "$.steps.0.parallel.0.with.design")
	link["template"] = "team.impact@2"
	args := steps[3].(Record)["with"].(Record)
	delete(args, "plan")
	check("missing", "$.steps.3.with.plan")
	args["plan"] = "$in.prompt"
	check("wrong", "$.steps.3.with.plan")
	if dir := os.Getenv("AO_WORKFLOW_TEST_INSPECTIONS"); dir != "" {
		var items []Template
		for _, ref := range keys(templates) {
			item := templates[ref]
			item.Source = canonical(load(item.Source))
			items = append(items, item)
		}
		data["catalogue"] = Record{"definitions": docs, "calls": calls, "templates": items, "examples": []Definition{}, "contracts": Contracts(), "records": RecordContracts(), "replacement": ReviewReplacement()}
		if err := os.WriteFile(filepath.Join(dir, "repairs.json"), []byte(canonical(data)), 0600); err != nil {
			t.Fatal(err)
		}
	}
}
