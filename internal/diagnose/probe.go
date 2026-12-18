package diagnose

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Answer is what an address said when asked, once.
type Answer struct {
	Port int
	// Dial is how connecting went: "" it connected, "refused", "timeout",
	// "dns", or the error.
	Dial   string
	Status int
	// Root is the status of the site's front page, asked when the address
	// itself is not found (0: not asked).
	Root int
	Err  string
}

// Ask asks a web address once, the way a browser would, without keeping what it says.
func Ask(ctx context.Context, open string) Answer {
	u, err := url.Parse(open)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return Answer{Err: "不是網址"}
	}
	a := Answer{Port: portOf(u)}
	host := net.JoinHostPort(u.Hostname(), strconv.Itoa(a.Port))
	c, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp", host)
	if err != nil {
		a.Dial = dialKind(err)
		return a
	}
	c.Close()
	a.Status, a.Err = get(ctx, open)
	if a.Status == http.StatusNotFound && u.Path != "" && u.Path != "/" {
		root := *u
		root.Path, root.RawQuery = "/", ""
		a.Root, _ = get(ctx, root.String())
	}
	return a
}

func get(ctx context.Context, address string) (int, string) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return 0, err.Error()
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err) {
			return 0, "連上了，但 4 秒內沒有回應"
		}
		return 0, err.Error()
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	return resp.StatusCode, ""
}

func portOf(u *url.URL) int {
	if p, err := strconv.Atoi(u.Port()); err == nil {
		return p
	}
	if u.Scheme == "https" {
		return 443
	}
	return 80
}

func dialKind(err error) string {
	var dns *net.DNSError
	switch {
	case errors.As(err, &dns):
		return "dns"
	case errors.Is(err, syscall.ECONNREFUSED) || strings.Contains(strings.ToLower(err.Error()), "refused") || strings.Contains(err.Error(), "拒絕"):
		return "refused"
	case os.IsTimeout(err) || errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	}
	return err.Error()
}

// Reach says whether a host on the internet can be reached (DNS and a TCP
// connection to 443), without sending anything.
func Reach(ctx context.Context, host string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(host, "443"))
	if err != nil {
		return dialKind(err)
	}
	c.Close()
	return ""
}
