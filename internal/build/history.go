package build

import "time"

// A block's history, like a git graph: the block and each feature inside it
// are lanes; every change is an entry on the lanes it touched. Entries come
// from the record (marks, reverts, labels, the block's own events), so the
// history is as tamper-proof as the event log.

// HistoryChange is one marked change inside an entry.
type HistoryChange struct {
	Seq      int64    `json:"seq"`
	Op       string   `json:"op"`
	Path     string   `json:"path,omitempty"`
	Command  string   `json:"command,omitempty"`
	Label    string   `json:"label"`
	Blocks   []string `json:"blocks"`
	Reverted bool     `json:"reverted,omitempty"`
	Preview  string   `json:"preview,omitempty"`
	Detail   string   `json:"detail,omitempty"`
}

// HistoryFile is one file an entry changed, and where its diff comes from:
// two tig trees, a Git commit, or the marks (steps) that made it.
type HistoryFile struct {
	Path   string  `json:"path"`
	Op     string  `json:"op"` // add, modify, delete
	Before string  `json:"before,omitempty"`
	After  string  `json:"after,omitempty"`
	Commit string  `json:"commit,omitempty"`
	Steps  []int64 `json:"steps,omitempty"` // the marks that made it, in order
}

// HistoryEntry is one node of the graph.
type HistoryEntry struct {
	ID    string    `json:"id"`
	Seq   int64     `json:"seq"`
	At    string    `json:"at"`
	Time  time.Time `json:"time"`
	Actor string    `json:"actor"`
	// Kind: construction, parameter, mark (marked again), external (changed
	// outside TealPrint), git (a commit), tig (found by a snapshot), revert,
	// label, block.
	Kind      string          `json:"kind"`
	Title     string          `json:"title"`
	Lanes     []string        `json:"lanes"`             // lanes it touched
	Outside   []string        `json:"outside,omitempty"` // other features it touched
	ChangeSet string          `json:"changeSet,omitempty"`
	Status    string          `json:"status,omitempty"` // the construction's status now
	Counts    map[string]int  `json:"counts,omitempty"` // op -> how many
	Changes   []HistoryChange `json:"changes,omitempty"`
	Files     []HistoryFile   `json:"files,omitempty"`
	Reverted  bool            `json:"reverted,omitempty"` // every change in it was taken back
}
