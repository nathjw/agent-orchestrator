package workflow

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

//go:embed implementation.yaml
var Implementation string

const (
	maxBytes  = 256 << 10
	maxNodes  = 128
	maxDepth  = 8
	maxWidth  = 8
	maxRepeat = 10
)

type Record = map[string]any

type Document struct {
	Fields    Record
	locations map[string]int
}

func keys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
func canonical(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}
func digest(v any) string            { return fmt.Sprintf("%x", sha256.Sum256([]byte(canonical(v)))) }
func (d Document) Canonical() string { return canonical(d.Fields) }

var namePattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,79}$`)
var revisionPattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.-]{0,100}@[1-9][0-9]{0,8}$`)

type Diagnostic struct {
	Reason, Expected, Actual string
	Agent, Step              string
	Document, Path           string
	Line                     int
	Problem                  string
}

func (d Diagnostic) Error() string {
	if d.Reason == "yaml" {
		return d.Problem
	}
	return fmt.Sprintf("%s:%d %s: %s", d.Document, d.Line, d.Path, d.Problem)
}

// Unwind nested field checks to the public import/compile boundary only.
func diagnose(err *error) {
	if p := recover(); p != nil {
		if d, ok := p.(Diagnostic); ok {
			*err = d
			return
		}
		panic(p)
	}
}
func (d Document) fail(path, msg string) {
	d.reject(path, msg, "", "", "")
}
func (d Document) reject(path, msg, reason, expected, actual string) {
	id, _ := d.Fields["id"].(string)
	loc := path
	for d.locations[loc] == 0 && strings.Contains(loc, ".") {
		loc = loc[:strings.LastIndexByte(loc, '.')]
	}
	panic(Diagnostic{Document: id, Path: path, Line: d.locations[loc], Problem: msg, Reason: reason, Expected: expected, Actual: actual})
}

func Import(source string) (doc Document, err error) {
	defer diagnose(&err)
	if len(source) > maxBytes {
		return doc, fmt.Errorf("source exceeds %d bytes", maxBytes)
	}
	dec := yaml.NewDecoder(bytes.NewBufferString(source))
	var root yaml.Node
	if err = dec.Decode(&root); err != nil {
		return doc, Diagnostic{Path: "$", Reason: "yaml", Problem: err.Error()}
	}
	if dec.Decode(new(yaml.Node)) != io.EOF {
		return doc, Diagnostic{Path: "$", Reason: "yaml", Problem: "expected one YAML document"}
	}
	doc.locations = map[string]int{}
	doc.Fields = doc.object("$", doc.read("$", root.Content[0], 0))
	return
}

func (d Document) read(path string, n *yaml.Node, depth int) any {
	d.locations[path] = n.Line
	if depth > 48 || n.Anchor != "" || n.Style&yaml.TaggedStyle != 0 || n.Kind == yaml.AliasNode {
		d.fail(path, "unsafe YAML feature or nesting")
	}
	switch n.ShortTag() {
	case "!!map":
		out := Record{}
		for i := 0; i < len(n.Content); i += 2 {
			key := n.Content[i]
			field := path + "." + key.Value
			if key.ShortTag() != "!!str" || key.Style&yaml.TaggedStyle != 0 || key.Anchor != "" || !namePattern.MatchString(key.Value) {
				d.fail(path, "invalid field "+key.Value)
			}
			if _, ok := out[key.Value]; ok {
				d.locations[field] = key.Line
				d.reject(field, "duplicate field", "duplicate", "", "")
			}
			out[key.Value] = d.read(field, n.Content[i+1], depth+1)
		}
		return out
	case "!!seq":
		out := []any{}
		for i, v := range n.Content {
			out = append(out, d.read(fmt.Sprintf("%s.%d", path, i), v, depth+1))
		}
		return out
	case "!!str":
		return n.Value
	case "!!bool":
		if n.Value == "true" || n.Value == "false" {
			return n.Value == "true"
		}
	case "!!int":
		if v, err := strconv.ParseInt(n.Value, 10, 32); err == nil && fmt.Sprint(v) == n.Value {
			return int(v)
		}
	}
	if strings.HasPrefix(path, "$.inputs.") && strings.HasSuffix(path, ".minItems") {
		d.reject(path, "minItems must be a nonnegative integer", "min_items", "integer", n.Value)
	}
	d.fail(path, "unsupported YAML value")
	return nil
}
func (d Document) object(p string, v any) Record {
	m, ok := v.(Record)
	if !ok {
		d.fail(p, "expected record")
	}
	return m
}
func (d Document) array(p string, v any) []any {
	a, ok := v.([]any)
	if !ok || len(a) == 0 {
		d.fail(p, "expected nonempty list")
	}
	return a
}
func (d Document) names(p string, v any) []string {
	var names []string
	for _, x := range d.array(p, v) {
		s, _ := x.(string)
		if !namePattern.MatchString(s) || slices.Contains(names, s) {
			d.fail(p, "invalid or duplicate name "+s)
		}
		names = append(names, s)
	}
	return names
}
func (d Document) closed(p string, m Record, fields string) {
	for _, k := range keys(m) {
		if !slices.Contains(strings.Fields(fields), k) {
			d.reject(p+"."+k, "unexpected field", "unsupported", "", "")
		}
	}
}

// Details keeps the source location and machine-readable subject separate
// from the display message, for both scoped and operator authoring.
func (d Diagnostic) Details() Record {
	out := Record{"document": d.Document, "path": d.Path, "line": d.Line, "problem": d.Problem}
	if d.Agent != "" {
		out["agent"], out["step"], out["code"] = d.Agent, d.Step, "agent_contract"
	}
	if strings.HasPrefix(d.Path, "$.agents.") {
		parts := strings.Split(d.Path, ".")
		out["agent"], out["code"] = parts[2], "agent_definition"
		if strings.HasSuffix(d.Path, ".template") {
			out["code"] = "agent_template"
		}
	}
	if strings.HasPrefix(d.Path, "$.inputs.") || d.Reason == "input_guarantee" {
		out["code"] = "input_contract"
		if d.Reason != "" {
			out["code"] = d.Reason
		}
	}
	if d.Reason != "" {
		out["reason"] = d.Reason
	}
	if d.Expected != "" {
		out["expected"] = d.Expected
	}
	if d.Actual != "" {
		out["actual"] = d.Actual
	}
	return out
}
