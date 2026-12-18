//go:build windows

package verify

import (
	"context"
	"sort"
	"time"
)

// ListeningOf is the ports a process and everything it started listen on:
// "go run" and "npm start" leave the listening to a program a few processes down.
// ok is false when it cannot be told.
func ListeningOf(pid int) (ports []int, ok bool) {
	if pid <= 0 {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := hidden(ctx, "netstat", "-ano").Output()
	if err != nil {
		return nil, false
	}
	table := listenTable(string(out))
	seen := map[int]bool{}
	for member := range familyOf(pid) {
		for _, p := range table[int(member)] {
			if !seen[p] {
				seen[p] = true
				ports = append(ports, p)
			}
		}
	}
	sort.Ints(ports)
	return ports, true
}
