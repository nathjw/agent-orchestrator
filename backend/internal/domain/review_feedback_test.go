package domain

import "testing"

func TestReviewMatchesPublishedID(t *testing.T) {
	for _, tc := range []struct {
		name, published, summary, url string
		want                          bool
	}{
		{"REST and GraphQL", "6102896316", "PRR_kwDOV2jm3c8AAAABa8MvnA", "https://github.com/o/r/pull/76#pullrequestreview-6102896316", true},
		{"same opaque ID", "PRR_kwDOV2jm3c8AAAABa8MvnA", "PRR_kwDOV2jm3c8AAAABa8MvnA", "", true},
		{"same REST ID", "6102896316", "6102896316", "", true},
		{"different review", "6102896317", "PRR_kwDOV2jm3c8AAAABa8MvnA", "https://github.com/o/r/pull/76#pullrequestreview-6102896316", false},
		{"missing identity", "", "", "", false},
		{"no fragment", "6102896316", "PRR_kwDOV2jm3c8AAAABa8MvnA", "https://github.com/o/r/pull/6102896316", false},
		{"invalid URL", "6102896316", "PRR_kwDOV2jm3c8AAAABa8MvnA", "http://%#pullrequestreview-6102896316", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ReviewMatchesPublishedID(tc.published, tc.summary, tc.url); got != tc.want {
				t.Fatalf("match = %v, want %v", got, tc.want)
			}
		})
	}
}
