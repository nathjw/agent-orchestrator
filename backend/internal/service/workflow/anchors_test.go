package workflow

import "testing"

func TestReviewCommentsUseRightHunksOfRequestedPath(t *testing.T) {
	diff := []byte(`diff --git a/source file b/source file
--- a/source file
+++ b/source file` + "\t" + `
@@ -1 +1,2 @@
 line
+++ b/other
@@ -9 +10 @@
-old
+new
@@ -20 +20,0 @@
-deleted
diff --git "a/caf\303\251" "b/caf\303\251"
--- "a/caf\303\251"
+++ "b/caf\303\251"
@@ -1 +6 @@
-old
+new
`)
	for _, tc := range []struct {
		path   string
		line   int
		inline bool
	}{
		{"source file", 0, false}, {"source file", 2, true}, {"source file", 3, false},
		{"source file", 10, true}, {"source file", 20, false}, {"source file", 6, false},
		{"other", 10, false}, {"café", 6, true}, {"café", 10, false},
	} {
		c := reviewComments(diff, []RequiredComment{{File: tc.path, Line: tc.line, Body: "finding"}})[0]
		if c.Path != tc.path || c.Body != ":robot: finding" {
			t.Fatal("lost finding", c)
		}
		if tc.inline {
			if c.Line != tc.line || c.Side != "RIGHT" || c.Subject != "" {
				t.Errorf("%+v expected inline, got %+v", tc, c)
			}
		} else if c.Line != 0 || c.Side != "" || c.Subject != "file" {
			t.Errorf("%+v expected same-file fallback, got %+v", tc, c)
		}
	}
}
