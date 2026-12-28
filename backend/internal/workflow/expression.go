package workflow

import (
	"fmt"
	"strings"
)

// The compiler resolves all projections and operator signatures before replay.
type expression struct {
	typ         *schema
	op          string
	literal     any
	path        []string
	inputPort   string      // workflow input preserved by this reference, if any
	stateSource *expression // initial binding identifies the exact repeat and field
	args        []*expression
}
type bindings map[string]*expression
type expansionError string

func (b bindings) eval(env Record) Record {
	m := Record{}
	remaining := maxBytes
	for _, k := range keys(b) {
		m[k] = b[k].eval(env)
		if !fits(m[k], &remaining, 0) {
			panic(expansionError(fmt.Sprintf("binding %s too large", k)))
		}
	}
	return m
}
func (b bindings) shape() scope {
	s := scope{}
	for k, e := range b {
		s[k] = e.typ
	}
	return s
}
func (t *schema) displayType() string {
	if t == nil {
		return ""
	}
	name := t.name
	if name == "" {
		name = t.kind
	}
	if t.elem != nil {
		name = t.elem.displayType() + "[]"
	}
	if t.optional {
		name += "?"
	}
	return name
}

func (d Document) bind(p string, v any, env, want scope) bindings {
	m := d.object(p, v)
	b := bindings{}
	for _, k := range keys(m) {
		e := d.expr(p+"."+k, m[k], env)
		if want != nil && !want[k].accepts(e.typ) {
			d.reject(p+"."+k, "unexpected or incompatible binding", "incompatible", want[k].displayType(), e.typ.displayType())
		}
		b[k] = e
	}
	for _, k := range keys(want) {
		if b[k] == nil && !want[k].optional {
			d.reject(p+"."+k, "missing input", "required", want[k].displayType(), "")
		}
	}
	return b
}

func (d Document) expr(p string, v any, env scope) *expression {
	e := &expression{literal: v}
	switch x := v.(type) {
	case bool:
		e.typ = boolType
	case int:
		e.typ = intType
	case string:
		e.typ = textType
		if strings.HasPrefix(x, "$$") {
			e.literal = x[1:]
			return e
		}
		if !strings.HasPrefix(x, "$") {
			return e
		}
		e.op = "ref"
		e.path = strings.Split(x[1:], ".")
		fields := env
		project := false
		for i, part := range e.path {
			e.typ = fields[strings.TrimSuffix(part, "[]")]
			if e.typ == nil {
				d.reject(p, "unresolved reference "+x, "source", "", "")
			}
			if strings.HasSuffix(part, "[]") {
				if project || e.typ.optional || e.typ.elem == nil || i == len(e.path)-1 {
					d.fail(p, "invalid projection")
				}
				project = true
				e.typ = e.typ.elem
			}
			if e.typ.optional && i < len(e.path)-1 {
				d.fail(p, "optional projection")
			}
			fields = e.typ.fields
		}
		if project {
			e.typ = list(e.typ)
		} else if len(e.path) == 2 {
			// Track only input and state references preserved unchanged
			// through transforms in this lexical scope.
			root, field := e.path[0], e.path[1]
			if root == "in" {
				e.inputPort = field
			} else if root == "state" {
				e.stateSource = env[root].projections[field]
			} else if source := env[root].projections[field]; source != nil {
				e.inputPort, e.stateSource = source.inputPort, source.stateSource
			}
		}
	case Record:
		if len(x) != 1 {
			d.fail(p, "expected one operator")
		}
		e.op = keys(x)[0]
		args := []any{x[e.op]}
		if a, ok := x[e.op].([]any); ok {
			args = a
		}
		if len(args) == 0 {
			d.fail(p, "missing argument")
		}
		for _, a := range args {
			e.args = append(e.args, d.expr(p+"."+e.op, a, env))
		}
		t := e.args[0].typ
		if e.op == "eq" && len(args) == 2 {
			u := e.args[1].typ
			if t.kind == u.kind && (t.kind == "Text" || t.kind == "Bool" || t.kind == "Int") && !t.optional && !u.optional {
				e.typ = boolType
			}
		} else if t.elem != nil && !t.optional {
			if e.op == "concat" {
				for _, a := range e.args {
					if !t.same(a.typ) {
						d.fail(p, "concat requires like lists")
					}
				}
				e.typ = t
			} else if len(args) == 1 {
				switch e.op {
				case "empty":
					e.typ = boolType
				case "all":
					if boolType.same(t.elem) {
						e.typ = boolType
					}
				case "flatten":
					if t.elem.elem != nil && !t.elem.optional {
						e.typ = t.elem
					}
				}
			}
		}
	}
	if e.typ == nil {
		d.fail(p, "unsupported expression or invalid argument types")
	}
	return e
}

func project(v any, path []string) any {
	if len(path) == 0 {
		return v
	}
	if r, ok := v.(Ref); ok {
		v = r.Fields
	}
	m := v.(Record)
	if key, ok := strings.CutSuffix(path[0], "[]"); ok {
		out := []any{}
		for _, item := range m[key].([]any) {
			out = append(out, project(item, path[1:]))
		}
		return out
	}
	return project(m[path[0]], path[1:])
}
func (e *expression) eval(env Record) any {
	switch e.op {
	case "":
		return e.literal
	case "ref":
		return project(env, e.path)
	case "eq":
		left, right := e.args[0].eval(env), e.args[1].eval(env)
		if _, unknown := left.(unknownText); unknown {
			panic(expansionError("decision field is unknown"))
		}
		if _, unknown := right.(unknownText); unknown {
			panic(expansionError("decision field is unknown"))
		}
		return left == right
	case "empty":
		return len(e.args[0].eval(env).([]any)) == 0
	case "all":
		for _, x := range e.args[0].eval(env).([]any) {
			if x != true {
				return false
			}
		}
		return true
	}
	out := []any{}
	for _, a := range e.args {
		xs := a.eval(env).([]any)
		if e.op == "flatten" {
			for _, x := range xs {
				out = append(out, x.([]any)...)
				if len(out) > maxBytes {
					panic(expansionError("flatten too large"))
				}
			}
		} else {
			out = append(out, xs...)
			if len(out) > maxBytes {
				panic(expansionError("concat too large"))
			}
		}
	}
	return out
}
