package pricing

import "testing"

func TestCanonicalProviderIDNormalizesLookupIdentity(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "trim and lowercase", raw: "  OpenAI  ", want: "openai"},
		{name: "z ai alias", raw: " Z.AI ", want: "zai"},
		{name: "already canonical", raw: "anthropic", want: "anthropic"},
		{name: "empty", raw: " \t ", want: ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := CanonicalProviderID(test.raw); got != test.want {
				t.Fatalf("CanonicalProviderID(%q) = %q, want %q", test.raw, got, test.want)
			}
		})
	}
}
