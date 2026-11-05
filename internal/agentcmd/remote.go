package agentcmd

import (
	"errors"
	"slices"
	"sync"
	"time"
)

// Remotes are the Remote Control sessions TealPrint started, one per
// project. Like an editor's own Remote Control, the agent runs in a process
// TealPrint holds, with no window: TealPrint keeps the link, how it stands,
// and what the agent asks, and ends it.
type Remotes struct {
	mu sync.Mutex
	on map[string]*remote
}

type remote struct {
	link  Link
	state RemoteState
}

// RemoteState is whether a project's Remote Control is on, and what it is.
type RemoteState struct {
	On bool `json:"on"`
	// Starting: asked for, the agent has not given the link yet.
	Starting bool      `json:"starting,omitempty"`
	Name     string    `json:"name,omitempty"`
	Agent    string    `json:"agent,omitempty"`
	Session  string    `json:"session,omitempty"`
	URL      string    `json:"url,omitempty"`
	Bridge   string    `json:"bridge,omitempty"`
	Since    time.Time `json:"since,omitempty"`
	// Asks: what the agent waits for the user to allow.
	Asks []Ask `json:"asks"`
	// Ended: why the last one stopped, when it stopped on its own.
	Ended string `json:"ended,omitempty"`
}

func NewRemotes() *Remotes { return &Remotes{on: map[string]*remote{}} }

// Start starts Remote Control for the project with connect; turn hears each
// turn of the conversation.
func (r *Remotes) Start(project string, st RemoteState, connect func(RemoteEvents) (Link, error), turn func(Turn)) error {
	r.mu.Lock()
	if cur := r.on[project]; cur != nil && (cur.state.On || cur.state.Starting) {
		r.mu.Unlock()
		return errors.New("Remote Control 已經開著")
	}
	st.On, st.Starting, st.Ended, st.Asks = false, true, "", nil
	rc := &remote{state: st}
	r.on[project] = rc
	r.mu.Unlock()

	edit := func(f func(*RemoteState)) {
		r.mu.Lock()
		defer r.mu.Unlock()
		f(&rc.state)
	}
	link, err := connect(RemoteEvents{
		Ask: func(a Ask) { edit(func(s *RemoteState) { s.Asks = append(s.Asks, a) }) },
		Settled: func(id string) {
			edit(func(s *RemoteState) { s.Asks = slices.DeleteFunc(s.Asks, func(a Ask) bool { return a.ID == id }) })
		},
		Bridge: func(b string) { edit(func(s *RemoteState) { s.Bridge = b }) },
		Turn: func(t Turn) {
			edit(func(s *RemoteState) {
				if t.Session != "" {
					s.Session = t.Session
				}
			})
			if turn != nil {
				turn(t)
			}
		},
		Ended: func(err error) {
			edit(func(s *RemoteState) {
				if s.On || s.Starting {
					s.On, s.Starting, s.Asks = false, false, nil
					s.Ended = "Remote Control 結束了"
					if err != nil {
						s.Ended = "Remote Control 結束了：" + err.Error()
					}
				}
			})
		},
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		rc.state.Starting, rc.state.Ended = false, err.Error()
		return err
	}
	if !rc.state.Starting { // stopped while starting
		link.Stop()
		return errors.New("Remote Control 在啟動時被關掉了")
	}
	rc.link = link
	rc.state.On, rc.state.Starting, rc.state.Since = true, false, time.Now()
	rc.state.URL, rc.state.Session = link.URL(), link.Session()
	return nil
}

// Answer answers what the agent asked.
func (r *Remotes) Answer(project, id string, allow bool) error {
	r.mu.Lock()
	rc := r.on[project]
	if rc == nil || rc.link == nil || !rc.state.On {
		r.mu.Unlock()
		return errors.New("Remote Control 沒有開著")
	}
	if !slices.ContainsFunc(rc.state.Asks, func(a Ask) bool { return a.ID == id }) {
		r.mu.Unlock()
		return errors.New("這個詢問已經回答過了（可能在手機上）")
	}
	rc.state.Asks = slices.DeleteFunc(rc.state.Asks, func(a Ask) bool { return a.ID == id })
	link := rc.link
	r.mu.Unlock()
	return link.Answer(id, allow)
}

// Stop ends the project's Remote Control.
func (r *Remotes) Stop(project string) error {
	r.mu.Lock()
	rc := r.on[project]
	if rc == nil || !(rc.state.On || rc.state.Starting) {
		r.mu.Unlock()
		return nil
	}
	rc.state.On, rc.state.Starting, rc.state.Ended, rc.state.Asks = false, false, "", nil
	link := rc.link
	r.mu.Unlock()
	if link == nil {
		return nil
	}
	return link.Stop()
}

// State of the project's Remote Control.
func (r *Remotes) State(project string) RemoteState {
	r.mu.Lock()
	defer r.mu.Unlock()
	if rc := r.on[project]; rc != nil {
		st := rc.state
		st.Asks = slices.Clone(st.Asks)
		if st.Asks == nil {
			st.Asks = []Ask{}
		}
		return st
	}
	return RemoteState{Asks: []Ask{}}
}

// StopAll ends every Remote Control (TealPrint is closing).
func (r *Remotes) StopAll() {
	r.mu.Lock()
	var ids []string
	for id := range r.on {
		ids = append(ids, id)
	}
	r.mu.Unlock()
	for _, id := range ids {
		r.Stop(id)
	}
}
