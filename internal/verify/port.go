package verify

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// A service wants a port, and something else may be on it. Finding that out
// before starting is what makes "it answers" mean the service is up: otherwise
// the program already there answers for it.

// Holder is what is on a port.
type Holder struct {
	PID  int    `json:"pid"`
	Name string `json:"name"`
}

// LocalPort is the port of a web address on this computer (0: it is not one).
func LocalPort(open string) int {
	if !IsURL(open) {
		return 0
	}
	u, err := url.Parse(open)
	if err != nil {
		return 0
	}
	switch strings.ToLower(u.Hostname()) {
	case "localhost", "127.0.0.1", "::1", "0.0.0.0":
	default:
		return 0
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil {
			return 0
		}
		return n
	}
	if u.Scheme == "https" {
		return 443
	}
	return 80
}

// Taken says whether something on this computer is on the port.
func Taken(port int) bool {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	if dial(addr) || dial(net.JoinHostPort("::1", strconv.Itoa(port))) {
		return true
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return true
	}
	l.Close()
	return false
}

// FreePort is the first port after from that nothing is on (0: none nearby).
func FreePort(from int) int {
	for p := from + 1; p <= from+200 && p < 65536; p++ {
		if !Taken(p) {
			return p
		}
	}
	return 0
}

// Replaceable says why a program on a port must not be stopped ("": it may).
func Replaceable(h Holder) string {
	name := strings.ToLower(h.Name)
	switch {
	case h.PID <= 0 || h.Name == "":
		return "看不出是哪個程式占用"
	case h.PID == os.Getpid() || strings.HasPrefix(name, "tealprint"):
		return "這是 TealPrint 自己"
	case h.PID <= 4 || name == "system" || name == "svchost.exe" || name == "wininit.exe" || name == "services.exe" || name == "lsass.exe":
		return "這是系統程式"
	}
	return ""
}

// WaitFree waits until nothing is on the port.
func WaitFree(port int, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for {
		if !Taken(port) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// OnPort is a service moved to another port: its address, and its command when
// the command names the port. inCommand says whether it does; when it does not,
// only the PORT environment variable tells the service.
func OnPort(s Spec, from, to int) (moved Spec, inCommand bool) {
	moved = s
	moved.Open = addressOn(s.Open, to)
	number := regexp.MustCompile(`(^|[\s=:"'])` + strconv.Itoa(from) + `($|[\s/"'])`)
	if number.MatchString(s.Command) {
		moved.Command = number.ReplaceAllString(s.Command, "${1}"+strconv.Itoa(to)+"${2}")
		inCommand = true
	}
	return moved, inCommand
}

func addressOn(open string, port int) string {
	u, err := url.Parse(open)
	if err != nil {
		return open
	}
	u.Host = net.JoinHostPort(u.Hostname(), strconv.Itoa(port))
	return u.String()
}

// MovedNote says what was done about a port, for whoever looks at the run.
func MovedNote(from, to int, inCommand bool) string {
	if inCommand {
		return fmt.Sprintf("%d 埠被占用，改用 %d：指令和位址都換了。", from, to)
	}
	return fmt.Sprintf("%d 埠被占用，改用 %d。指令裡沒有寫埠號，TealPrint 用環境變數 PORT=%d 告訴它；這個程式不理會 PORT 的話，要在它自己的設定裡改。", from, to, to)
}

// listeners reads netstat -ano: who listens on the port. It goes by the foreign
// address, not the state, because the state's word is translated on some Windows.
func listeners(netstat string, port int) []int {
	var out []int
	want := ":" + strconv.Itoa(port)
	for _, line := range strings.Split(netstat, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || !strings.EqualFold(f[0], "TCP") || !strings.HasSuffix(f[1], want) || !strings.HasSuffix(f[2], ":0") {
			continue
		}
		pid, err := strconv.Atoi(f[len(f)-1])
		if err != nil {
			continue
		}
		seen := false
		for _, p := range out {
			seen = seen || p == pid
		}
		if !seen {
			out = append(out, pid)
		}
	}
	return out
}

// listenTable reads netstat -ano: the ports each process listens on.
func listenTable(netstat string) map[int][]int {
	out := map[int][]int{}
	for _, line := range strings.Split(netstat, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || !strings.EqualFold(f[0], "TCP") || !strings.HasSuffix(f[2], ":0") {
			continue
		}
		pid, err := strconv.Atoi(f[len(f)-1])
		at := strings.LastIndexByte(f[1], ':')
		if err != nil || at < 0 {
			continue
		}
		port, err := strconv.Atoi(f[1][at+1:])
		if err != nil || port <= 0 {
			continue
		}
		seen := false
		for _, p := range out[pid] {
			seen = seen || p == port
		}
		if !seen {
			out[pid] = append(out[pid], port)
		}
	}
	return out
}

// taskName reads tasklist /FO CSV /NH: the first field of its only line. When
// no process matches, the line is a sentence with no quotes.
func taskName(tasklist string) string {
	line := strings.TrimSpace(tasklist)
	if !strings.HasPrefix(line, `"`) {
		return ""
	}
	name, _, _ := strings.Cut(line[1:], `"`)
	return name
}
