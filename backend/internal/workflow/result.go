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
	case int, bool, nil:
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
func validateModel(e Effect, r Response) error {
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
	var visit func(string, any) error
	visit = func(path string, v any) error {
		switch x := v.(type) {
		case Ref:
			if !allowed[x.ID] && (path != "result" || r.Issued == nil || r.Issued.ID != x.ID || r.Issued.Kind != x.Kind) {
				return fmt.Errorf("%s: unverified source", path)
			}
		case Record:
			for _, k := range keys(x) {
				if k == "line" && x[k] != nil {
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

// CheckSubmission lets the isolated reader return a diagnostic before
// committing a vote. The reducer independently validates the receipt.
func CheckSubmission(e Effect, kind string, value Record) error {
	_, types := contracts().schemas()
	if err := checked(types.resolve("result", kind, 0), "result", value); err != nil {
		return err
	}
	return validateModel(e, Response{Result: value})
}
