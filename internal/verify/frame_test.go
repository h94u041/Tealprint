package verify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFrameRefusal(t *testing.T) {
	cases := []struct {
		name, header, value string
		refused             bool
	}{
		{"nothing said", "", "", false},
		{"x-frame-options", "X-Frame-Options", "DENY", true},
		{"same origin only", "X-Frame-Options", "SAMEORIGIN", true},
		{"csp names who may", "Content-Security-Policy", "default-src 'self'; frame-ancestors 'self'", true},
		{"csp lets anyone", "Content-Security-Policy", "frame-ancestors *", false},
		{"csp says nothing about it", "Content-Security-Policy", "default-src 'self'", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if c.header != "" {
					w.Header().Set(c.header, c.value)
				}
			}))
			defer srv.Close()
			why := FrameRefusal(context.Background(), srv.URL)
			if (why != "") != c.refused {
				t.Fatalf("refusal %q, want refused=%v", why, c.refused)
			}
			if c.refused && !strings.Contains(why, c.header) {
				t.Fatalf("it should say what refused: %q", why)
			}
		})
	}
}

// Nothing answering may only mean it is still coming up.
func TestFrameRefusalWithNobodyThere(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	if why := FrameRefusal(context.Background(), url); why != "" {
		t.Fatalf("got %q", why)
	}
	if why := FrameRefusal(context.Background(), "::not a url"); why != "" {
		t.Fatalf("got %q", why)
	}
}
