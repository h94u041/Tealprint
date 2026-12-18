package verify

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// A page can refuse to be shown inside another page. The browser then draws nothing
// and does not say why, so TealPrint asks first and can tell you.

// FrameRefusal says why a web address will not show inside another page; "" when
// nothing says it will not, including when it does not answer at all: it may still
// be coming up, and trying costs nothing.
func FrameRefusal(ctx context.Context, url string) string {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return ""
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return ""
	}
	resp.Body.Close()
	return refusalIn(resp.Header)
}

func refusalIn(h http.Header) string {
	if v := strings.TrimSpace(h.Get("X-Frame-Options")); v != "" {
		return "它不讓別的頁面嵌入（X-Frame-Options: " + v + "）"
	}
	for _, policy := range h.Values("Content-Security-Policy") {
		for _, directive := range strings.Split(policy, ";") {
			fields := strings.Fields(directive)
			if len(fields) == 0 || !strings.EqualFold(fields[0], "frame-ancestors") {
				continue
			}
			if len(fields) == 2 && fields[1] == "*" {
				continue
			}
			return "它不讓別的頁面嵌入（Content-Security-Policy: " + strings.TrimSpace(directive) + "）"
		}
	}
	return ""
}
