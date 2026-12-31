package caller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMiddlewareKeepsOnlyABoundedCaller(t *testing.T) {
	for _, tc := range []struct{ name, header, want string }{
		{name: "agent", header: "proj-1", want: "proj-1"},
		{name: "none", header: "", want: ""},
		{name: "oversize", header: strings.Repeat("x", maxLen+1), want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			handler := Middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = From(r.Context()) }))
			req := httptest.NewRequest(http.MethodPost, "/api/v1/sessions", nil)
			if tc.header != "" {
				req.Header.Set(Header, tc.header)
			}
			handler.ServeHTTP(httptest.NewRecorder(), req)
			if got != tc.want {
				t.Fatalf("caller = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestInvocationPreviewSegments(t *testing.T) {
	const base = "/api/v1/sessions/worker/preview/files/"
	for _, name := range []string{"daily%20report.txt", "folder/%C3%A9.txt"} {
		if !InvocationRoute(http.MethodGet, base+name+"?source=artifact&raw=true", "worker") {
			t.Errorf("rejected %s", name)
		}
	}
	for _, name := range []string{"", ".", "..", "%2e%2E", "sub/../file", "%252e%252e", "dir%2Ffile", "dir%5Cfile", "dir//file", "%00", "%FF", "%xx"} {
		if InvocationRoute(http.MethodGet, base+name, "worker") {
			t.Errorf("accepted %q", name)
		}
	}
	for _, path := range []string{"/api/v1/sessions/other/preview/files/daily%20report.txt", "/api/v1/sessions/worker%2Fpreview/files/file", "/api/v1/guides/%2e%2e"} {
		if InvocationRoute(http.MethodGet, path, "worker") {
			t.Errorf("accepted %q", path)
		}
	}
}
