package workflow

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Check expansion before marshalling. A tiny projection may repeat one
// large input many times. Reject cyclic, oversized or non-contract data.
func fits(v any, remaining *int, depth int) bool {
	*remaining--
	if depth > 48 || *remaining < 0 {
		return false
	}
	switch x := v.(type) {
	case string:
		*remaining -= len(x)
	case Record:
		for k, y := range x {
			*remaining -= len(k)
			if !fits(y, remaining, depth+1) {
				return false
			}
		}
	case []any:
		for _, y := range x {
			if !fits(y, remaining, depth+1) {
				return false
			}
		}
	case Ref:
		*remaining -= len(x.Kind) + len(x.ID)
		return fits(x.Fields, remaining, depth+1)
	case int, bool, nil, unknownText:
	default:
		return false
	}
	return *remaining >= 0
}
func checked(t *schema, path string, v any) (err error) {
	defer func() {
		if v := recover(); v != nil {
			if msg, ok := v.(expansionError); ok {
				err = fmt.Errorf("%s: %s", path, msg)
				return
			}
			panic(v)
		}
	}()
	remaining := maxBytes
	if !fits(v, &remaining, 0) {
		return fmt.Errorf("%s: invalid or oversized result", path)
	}
	b, err := json.Marshal(v)
	if err != nil || len(b) > maxBytes {
		return fmt.Errorf("%s: invalid or oversized result", path)
	}
	return t.validate(path, v)
}

// ArtifactChunkBytes keeps each raw reply below the scoped CLI transport cap.
// A short chunk (including zero bytes) ends the file.
const ArtifactChunkBytes = 8 << 20

// AssignedArtifacts returns the daemon-issued file IDs bound to this effect.
// Text and ordinary records that resemble a Ref confer no access.
func (e Effect) AssignedArtifacts() map[string]bool {
	allowed := map[string]bool{}
	var collect func(any)
	collect = func(v any) {
		switch x := v.(type) {
		case Ref:
			if x.Kind == "Artifact" {
				allowed[x.ID] = true
			}
		case Record:
			for _, y := range x {
				collect(y)
			}
		case []any:
			for _, y := range x {
				collect(y)
			}
		}
	}
	collect(e.Inputs)
	return allowed
}

func validateModel(e Effect, r Response, review bool) error {
	allowed := e.AssignedArtifacts()
	var visit func(string, any) error
	visit = func(path string, v any) error {
		switch x := v.(type) {
		case Ref:
			if !allowed[x.ID] && (path != "result" || r.Issued == nil || r.Issued.ID != x.ID || r.Issued.Kind != x.Kind) {
				return fmt.Errorf("%s: unverified source", path)
			}
		case Record:
			for _, k := range keys(x) {
				if review && k == "line" && x[k] != nil {
					if line, ok := x[k].(int); ok && line <= 0 {
						return fmt.Errorf("%s.line: expected positive line", path)
					}
				}
				if err := visit(path+"."+k, x[k]); err != nil {
					return err
				}
			}
		case []any:
			for i, item := range x {
				if err := visit(fmt.Sprintf("%s.%d", path, i), item); err != nil {
					return err
				}
			}
		case string:
			if strings.TrimSpace(x) == "" {
				return fmt.Errorf("%s: blank result", path)
			}
		}
		return nil
	}
	return visit("result", r.Result)
}

// OutputContract describes only the reachable return types. Keep named
// records separate so repeated fields cannot multiply large predicates.
func (r Role) OutputContract() string {
	if r.Result == "Artifact" {
		return `Use {"content":"the complete nonblank document"}. AO creates its artifact ID.`
	}
	defs, rules := Record{}, Record{}
	var describe func(*schema) any
	describe = func(t *schema) any {
		if t.optional {
			required := *t
			required.optional = false
			return Record{"optional": describe(&required)}
		}
		if t.elem != nil {
			return Record{"list": describe(t.elem)}
		}
		if len(t.enum) > 0 {
			return Record{"enum": t.enum}
		}
		if t.kind != "record" {
			return t.kind
		}
		if defs[t.name] == nil {
			fields := Record{}
			defs[t.name] = fields
			for k, f := range t.fields {
				fields[k] = describe(f)
			}
			if t.rule != "" {
				rules[t.name] = json.RawMessage(t.rule)
			}
		}
		return t.name
	}
	root := describe(r.output)
	if r.output.kind != "record" {
		root = Record{"value": root}
	}
	contract := Record{"return": root, "records": defs, "validate": rules}
	hint := ""
	if r.review {
		hint = "Finding lines, when present, must be positive. "
	}
	return hint + "Return only the fields specified. Omit absent optional fields. Text is nonblank, Int is a signed 32-bit integer, Bool is boolean, list means JSON array, enum means one listed string. Artifact means an exact supplied file ID string. Each validation must be true for its record ($value). Limit 256 KiB. Contract: " + canonical(contract)
}

// BindSubmission interprets strings as references only at declared Artifact
// leaves. validateModel then checks them against this attempt's inputs.
func (r Role) BindSubmission(e Effect, payload Record) (any, error) {
	t := r.output
	if t == nil || t.kind == "Artifact" {
		return nil, fmt.Errorf("missing structured output contract")
	}
	var value any = payload
	if t.kind != "record" {
		if len(payload) != 1 || payload["value"] == nil {
			return nil, fmt.Errorf("result: expected only value")
		}
		value = payload["value"]
	}
	value = t.bindArtifacts(value)
	if err := checked(t, "result", value); err != nil {
		return nil, err
	}
	if err := validateModel(e, Response{Result: value}, r.review); err != nil {
		return nil, err
	}
	return value, nil
}

func (t *schema) bindArtifacts(v any) any {
	switch x := v.(type) {
	case string:
		if t.kind == "Artifact" {
			return Ref{Kind: "Artifact", ID: x}
		}
	case []any:
		if t.elem != nil {
			for i, item := range x {
				x[i] = t.elem.bindArtifacts(item)
			}
		}
	case Record:
		for k, item := range x {
			if f := t.fields[k]; f != nil {
				x[k] = f.bindArtifacts(item)
			}
		}
	}
	return v
}
