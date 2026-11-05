package flowapi

import (
	"strings"
	"sync"
	"time"

	"tealprint/internal/build"
	"tealprint/internal/graph"
	"tealprint/internal/policy"
)

// sameRequestWindow: the same request sent again this soon is a second click,
// not a second request (item 9: clicking 施工 twice queued it twice).
const sameRequestWindow = 10 * time.Second

// sent keeps the requests just made, to tell a repeated click from a new one.
type sent struct {
	mu     sync.Mutex
	recent map[string]sentRequest
}

type sentRequest struct {
	id string
	at time.Time
}

func newSent() *sent { return &sent{recent: map[string]sentRequest{}} }

func requestKey(pid, text string, scope []string, build, queue bool) string {
	flags := ""
	if build {
		flags += "b"
	}
	if queue {
		flags += "q"
	}
	return pid + "\x00" + strings.TrimSpace(text) + "\x00" + strings.Join(scope, ",") + "\x00" + flags
}

// claim reports the request already made for key just now and still going
// (a repeated click), or "" and holds the key while the new one is made.
func (s *sent) claim(key string, now time.Time, still func(id string) bool) (id string, wait bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, r := range s.recent {
		if now.Sub(r.at) > sameRequestWindow {
			delete(s.recent, k)
		}
	}
	if r, ok := s.recent[key]; ok && (r.id == "" || still(r.id)) {
		return r.id, r.id == "" // "": the first click is still being made
	}
	s.recent[key] = sentRequest{at: now}
	return "", false
}

// made records the request made for key; "" lets the key go (it failed).
func (s *sent) made(key, id string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == "" {
		delete(s.recent, key)
		return
	}
	s.recent[key] = sentRequest{id: id, at: now}
}

// going reports whether the request is still on its way: planning, or its
// proposal waiting, approved or being built. One that ended can be sent again.
func going(p build.Project, requestID string) bool {
	pr := p.Engine.Projection()
	req, ok := pr.Detail(requestID)
	if !ok {
		return false
	}
	if req.Node.Attrs["status"] == policy.StatusPlanning {
		return true
	}
	on := false
	pr.Read(func(g *graph.Graph, _ int64) {
		for _, cs := range g.Nodes() {
			if cs.Type != "ChangeSet" || cs.Attrs["request"] != requestID {
				continue
			}
			switch cs.Attrs["status"] {
			case policy.StatusWaiting, policy.StatusProposed, policy.StatusApproved, policy.StatusBuilding:
				on = true
			}
		}
	})
	return on
}
