package renderpage

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

var cssResource = regexp.MustCompile(`(?i)url\(\s*["']?([^\s)"']+)|@import\s+["']([^"']+)`)

// HasBlockedResources detects declarative dependencies without reading any
// filesystem or network resource. Runtime script fetches remain CSP-blocked.
func HasBlockedResources(data []byte) bool {
	blocked := func(value string) bool {
		v := strings.ToLower(strings.TrimSpace(value))
		return v != "" && !strings.HasPrefix(v, "data:") && !strings.HasPrefix(v, "#")
	}
	cssBlocked := func(value string) bool {
		for _, m := range cssResource.FindAllStringSubmatch(value, -1) {
			if blocked(m[1]) || blocked(m[2]) {
				return true
			}
		}
		return false
	}
	z := html.NewTokenizer(bytes.NewReader(data))
	style := false
	for {
		switch z.Next() {
		case html.ErrorToken:
			return !errors.Is(z.Err(), io.EOF)
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			style = t.Data == "style"
			for _, a := range t.Attr {
				if a.Key == "style" && cssBlocked(a.Val) {
					return true
				}
				if a.Key == "srcset" && strings.TrimSpace(a.Val) != "" {
					return true
				}
				if a.Key == "src" || a.Key == "poster" || a.Key == "data" && t.Data == "object" || a.Key == "href" && (t.Data == "link" || t.Data == "use") {
					if blocked(a.Val) {
						return true
					}
				}
			}
		case html.TextToken:
			if style && cssBlocked(string(z.Text())) {
				return true
			}
		case html.EndTagToken:
			style = false
		}
	}
}
