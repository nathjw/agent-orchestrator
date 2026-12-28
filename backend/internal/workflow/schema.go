package workflow

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Ref is an opaque value supplied by a trusted adapter. ID identifies immutable
// evidence, never a path. A decoded model object cannot satisfy this Go type.
type Ref struct {
	Kind, ID string
	Fields   Record
}

type schema struct {
	name        string
	producer    string
	projections bindings // identity sources for transform fields and repeat state
	kind        string
	fields      scope
	elem        *schema
	optional    bool
	enum        []string
	rule        string
	check       *expression
}
type scope map[string]*schema

func record(fields scope) *schema { return &schema{kind: "record", fields: fields} }
func list(t *schema) *schema      { return &schema{kind: "list", elem: t} }
func optional(t *schema) *schema  { s := *t; s.optional = true; return &s }

var (
	textType = &schema{kind: "Text"}
	boolType = &schema{kind: "Bool"}
	intType  = &schema{kind: "Int"}
)

func (t *schema) accepts(s *schema) bool {
	if t != nil && t == s {
		return true
	}
	if t == nil || s == nil || (!t.optional && s.optional) || t.kind != s.kind || t.rule != s.rule || !slices.Equal(t.enum, s.enum) {
		return false
	}
	if t.elem != nil {
		return t.elem.same(s.elem)
	}
	if len(t.fields) != len(s.fields) {
		return false
	}
	for k, f := range t.fields {
		if !f.same(s.fields[k]) {
			return false
		}
	}
	return true
}
func (t *schema) same(s *schema) bool { return t.accepts(s) && t.optional == s.optional }

type schemas struct {
	Document
	known       scope
	defs, rules Record
	remaining   int
}

func (d Document) types(base scope) *schemas {
	s := &schemas{Document: d, known: maps.Clone(base), remaining: 4096}
	if v, ok := d.Fields["types"]; ok {
		s.defs = d.object("$.types", v)
	}
	if v, ok := d.Fields["validate"]; ok {
		s.rules = d.object("$.validate", v)
	}
	for _, k := range keys(s.rules) {
		if s.defs[k] == nil {
			d.fail("$.validate."+k, "expected local record")
		}
	}
	for _, k := range keys(s.defs) {
		if base[k] != nil {
			d.fail("$.types."+k, "reserved type")
		}
		s.resolve("$.types."+k, k, 0)
	}
	return s
}
func (s *schemas) fields(p string, v any, depth int) scope {
	m := s.object(p, v)
	fields := scope{}
	for _, k := range keys(m) {
		fields[k] = s.resolve(p+"."+k, m[k], depth+1)
	}
	return fields
}
func (s *schemas) resolve(p string, v any, depth int) *schema {
	s.remaining--
	if depth > 16 || s.remaining < 0 {
		s.fail(p, "schema expansion limit")
	}
	if m, ok := v.(Record); ok {
		s.closed(p, m, "enum")
		return &schema{kind: "Text", enum: s.names(p+".enum", m["enum"])}
	}
	name, _ := v.(string)
	if strings.HasSuffix(name, "?") {
		return optional(s.resolve(p, strings.TrimSuffix(name, "?"), depth+1))
	}
	if strings.HasSuffix(name, "[]") {
		return list(s.resolve(p, strings.TrimSuffix(name, "[]"), depth+1))
	}
	if t, ok := s.known[name]; ok {
		if t == nil {
			s.reject(p, "recursive type "+name, "recursive_type", "", name)
		}
		return t
	}
	def, ok := s.defs[name]
	if !ok {
		s.reject(p, "unknown type "+name, "unknown_type", "", name)
	}
	s.known[name] = nil
	t := record(s.fields("$.types."+name, def, depth))
	t.name = name
	if rule, ok := s.rules[name]; ok {
		t.rule = canonical(rule)
		path := "$.validate." + name
		t.check = s.expr(path, rule, scope{"value": t})
		if !boolType.accepts(t.check.typ) {
			s.reject(path, "expected Boolean validation", "validator", "Bool", t.check.typ.displayType())
		}
	}
	remaining := 4096
	var count func(*schema, int)
	count = func(v *schema, level int) {
		remaining--
		if remaining < 0 || level > 16 {
			s.fail(p, "expanded schema limit")
		}
		if v.elem != nil {
			count(v.elem, level+1)
		}
		for _, child := range v.fields {
			count(child, level+1)
		}
	}
	count(t, 0)
	s.known[name] = t
	return t
}

type valueError struct {
	path, code, message string
}

func (e valueError) Error() string { return e.path + ": " + e.message }

// Validate closed values recursively, including nested record constraints.
func (t *schema) validate(p string, v any) error {
	if v == nil && t.optional {
		return nil
	}
	switch t.kind {
	case "Text":
		if _, unknown := v.(unknownText); unknown && len(t.enum) == 0 {
			return nil
		}
		if x, ok := v.(string); ok && (len(t.enum) == 0 || slices.Contains(t.enum, x)) {
			return nil
		}
		if len(t.enum) > 0 {
			return valueError{p, "invalid_enum", "expected one of " + strings.Join(t.enum, ", ")}
		}
	case "Bool":
		if _, ok := v.(bool); ok {
			return nil
		}
	case "Int":
		if _, ok := v.(int); ok {
			return nil
		}
	case "list":
		if a, ok := v.([]any); ok {
			for i, x := range a {
				if err := t.elem.validate(fmt.Sprintf("%s.%d", p, i), x); err != nil {
					return err
				}
			}
			return nil
		}
	default:
		if t.kind != "record" {
			ref, ok := v.(Ref)
			if !ok || ref.Kind != t.kind || strings.TrimSpace(ref.ID) == "" {
				break
			}
			if len(t.fields) == 0 && len(ref.Fields) == 0 {
				return nil
			}
			v = ref.Fields
		}
		if m, ok := v.(Record); ok {
			for _, k := range keys(m) {
				if t.fields[k] == nil {
					return valueError{p + "." + k, "unexpected_field", "unexpected field"}
				}
			}
			for _, k := range keys(t.fields) {
				if _, present := m[k]; !present && !t.fields[k].optional {
					return valueError{p + "." + k, "required", "expected " + t.fields[k].kind}
				}
				if err := t.fields[k].validate(p+"."+k, m[k]); err != nil {
					return err
				}
			}
			if t.check != nil && t.check.eval(Record{"value": v}) != true {
				return valueError{p, "validation_failed", "validation failed"}
			}
			return nil
		}
	}
	return valueError{p, "invalid_type", "expected " + t.kind}
}
