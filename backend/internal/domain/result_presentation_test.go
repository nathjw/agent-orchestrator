package domain

import (
	"strings"
	"testing"
)

func TestResultMetadataBounds(t *testing.T) {
	valid := PlanningReference{Kind: "artifact", Reference: "report.md"}
	for _, ref := range []PlanningReference{{Kind: "alien", Reference: "x"}, {Kind: "artifact", Reference: ""}, {Kind: "artifact", Reference: "x", Version: -1}, {Kind: "artifact", Reference: "x", Caption: strings.Repeat("x", 201)}, {Kind: "artifact", Reference: "x", Supporting: []PlanningReference{{Kind: "artifact", Reference: "y", Supporting: []PlanningReference{valid}}}}} {
		if ValidateResultReferences([]PlanningReference{ref}) == nil {
			t.Fatalf("accepted malformed %+v", ref)
		}
	}
	refs := make([]PlanningReference, 101)
	for i := range refs {
		refs[i] = valid
	}
	if ValidateResultReferences(refs) == nil {
		t.Fatal("unbounded references")
	}
}
