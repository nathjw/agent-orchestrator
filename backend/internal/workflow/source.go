package workflow

import (
	"io/fs"
	"slices"
	"strings"
	"unicode"
)

const MaxSourcePaths = 64

// SourceSelection is literal configuration from the pinned root document.
// It is never evaluated as an expression or supplied by an agent.
type SourceSelection struct {
	Repository         string
	Required, Optional []string
}

type sourceScope struct{ design, review SourceSelection }

func (s SourceSelection) clone() SourceSelection {
	return SourceSelection{Repository: s.Repository, Required: slices.Clone(s.Required), Optional: slices.Clone(s.Optional)}
}

func (p Plan) DesignSource() SourceSelection { return p.source.design.clone() }
func (p Plan) ReviewSource() SourceSelection { return p.source.review.clone() }

func ValidSourcePath(name string) bool {
	if len(name) > 512 || name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:*?[]") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.EqualFold(part, ".git") {
			return false
		}
	}
	return true
}

func (d Document) sourceScope(value any) sourceScope {
	const path = "$.sourceScope"
	m := d.object(path, value)
	d.closed(path, m, "design review")
	if len(m) == 0 {
		d.fail(path, "select design or review source")
	}
	var out sourceScope
	for _, key := range keys(m) {
		p := path + "." + key
		s := d.object(p, m[key])
		d.closed(p, s, "repository required optional")
		target := &out.design
		if key == "review" {
			target = &out.review
		}
		if v, ok := s["repository"]; ok {
			name, _ := v.(string)
			if !ValidSourcePath(name) || strings.Contains(name, "/") {
				d.fail(p+".repository", "expected a registered repository name")
			}
			target.Repository = name
		}
		seen := map[string]bool{}
		read := func(field string) []string {
			var paths []string
			for _, v := range d.array(p+"."+field, s[field]) {
				name, _ := v.(string)
				if !ValidSourcePath(name) || seen[name] {
					d.fail(p+"."+field, "expected distinct literal repository-relative file paths")
				}
				seen[name] = true
				paths = append(paths, name)
			}
			return paths
		}
		target.Required = read("required")
		if _, ok := s["optional"]; ok {
			target.Optional = read("optional")
		}
		if len(seen) > MaxSourcePaths {
			d.fail(p, "select at most 64 source paths")
		}
	}
	return out
}
