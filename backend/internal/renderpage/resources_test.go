package renderpage

import "testing"

func TestBlockedResources(t *testing.T) {
	for _, s := range []string{`<img src="sibling.png">`, `<script src="https://cdn.example/x.js"></script>`, `<style>body{background:url(bg.png)}</style>`, `<style>@import "x.css";</style>`, `<link href="missing.css" rel="stylesheet">`, `<video poster="p.png">`, `<img srcset="a.png 2x">`} {
		if !HasBlockedResources([]byte(s)) {
			t.Errorf("missed %s", s)
		}
	}
	for _, s := range []string{`<p>Plain</p>`, `<img src="data:image/png;base64,eA==">`, `<a href="https://example.com">link</a>`, `<style>body{color:red}</style>`, `<svg><use href="#x"/></svg>`} {
		if HasBlockedResources([]byte(s)) {
			t.Errorf("blocked %s", s)
		}
	}
}
