package domain

import (
	"strings"
	"testing"
)

func TestPromptGuidanceInheritanceAndValidation(t *testing.T) {
	host := PromptGuidance{Implementation: "host implementation", Review: "host review"}
	project := PromptGuidance{Review: "project review", Planning: " \n "}
	got := ResolvePromptGuidance(host, project)
	if got.Implementation != host.Implementation || got.Review != project.Review || got.Planning != DefaultPromptGuidance().Planning {
		t.Fatalf("resolved: %+v", got)
	}
	if ResolvePromptGuidance(host, PromptGuidance{}).Review != host.Review {
		t.Fatal("reset did not inherit")
	}
	for _, bad := range []string{strings.Repeat("é", MaxPromptGuidanceBytes/2+1), "bad\x00text", string([]byte{0xff})} {
		for _, g := range []PromptGuidance{{Implementation: bad}, {Review: bad}, {Planning: bad}} {
			if g.Validate() == nil {
				t.Fatal("invalid text accepted")
			}
			if (ProjectConfig{PromptGuidance: g}).Validate() == nil {
				t.Fatal("invalid project advice accepted")
			}
		}
	}
	if err := (PromptGuidance{Review: strings.Repeat("x", MaxPromptGuidanceBytes)}).Validate(); err != nil {
		t.Fatal(err)
	}
}
