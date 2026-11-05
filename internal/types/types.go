// Package types is the type registry. Node and edge types are data: they can be
// registered and versioned without changing the core.
package types

import (
	"fmt"
	"sort"
	"sync"
)

// NodeType describes a kind of graph node.
type NodeType struct {
	Name        string `json:"name"`
	Version     int    `json:"version"`
	Description string `json:"description"`
	Builtin     bool   `json:"builtin"`
}

// EdgeType describes a kind of graph edge. Empty From/To accept any node type.
type EdgeType struct {
	Name        string   `json:"name"`
	Version     int      `json:"version"`
	Description string   `json:"description"`
	From        []string `json:"from,omitempty"`
	To          []string `json:"to,omitempty"`
	// Layering marks edges that define the vertical layer (dependency depth).
	Layering bool `json:"layering,omitempty"`
	Builtin  bool `json:"builtin"`
}

// Registry holds the known types. It is safe for concurrent use.
type Registry struct {
	mu    sync.RWMutex
	nodes map[string]NodeType
	edges map[string]EdgeType
}

// NewRegistry returns a registry preloaded with the builtin types (spec 4.2).
func NewRegistry() *Registry {
	r := &Registry{nodes: map[string]NodeType{}, edges: map[string]EdgeType{}}
	for _, n := range builtinNodes {
		n.Builtin = true
		r.nodes[n.Name] = n
	}
	for _, e := range builtinEdges {
		e.Builtin = true
		r.edges[e.Name] = e
	}
	return r
}

// RegisterNode adds or upgrades a node type. Versions may only increase.
func (r *Registry) RegisterNode(t NodeType) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if old, ok := r.nodes[t.Name]; ok && t.Version <= old.Version {
		return fmt.Errorf("types: node type %q already at version %d", t.Name, old.Version)
	}
	r.nodes[t.Name] = t
	return nil
}

// RegisterEdge adds or upgrades an edge type. Versions may only increase.
func (r *Registry) RegisterEdge(t EdgeType) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if old, ok := r.edges[t.Name]; ok && t.Version <= old.Version {
		return fmt.Errorf("types: edge type %q already at version %d", t.Name, old.Version)
	}
	r.edges[t.Name] = t
	return nil
}

// Node returns the node type with the given name.
func (r *Registry) Node(name string) (NodeType, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.nodes[name]
	return t, ok
}

// Edge returns the edge type with the given name.
func (r *Registry) Edge(name string) (EdgeType, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.edges[name]
	return t, ok
}

// CheckEdge reports whether an edge of type name may connect fromType to toType.
func (r *Registry) CheckEdge(name, fromType, toType string) error {
	t, ok := r.Edge(name)
	if !ok {
		return fmt.Errorf("types: unknown edge type %q", name)
	}
	if len(t.From) > 0 && !contains(t.From, fromType) {
		return fmt.Errorf("types: edge %q cannot start at %q", name, fromType)
	}
	if len(t.To) > 0 && !contains(t.To, toType) {
		return fmt.Errorf("types: edge %q cannot end at %q", name, toType)
	}
	return nil
}

// LayeringEdges returns the names of edges that define layers.
func (r *Registry) LayeringEdges() map[string]bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := map[string]bool{}
	for name, t := range r.edges {
		if t.Layering {
			out[name] = true
		}
	}
	return out
}

// List returns all types sorted by name.
func (r *Registry) List() ([]NodeType, []EdgeType) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	nodes := make([]NodeType, 0, len(r.nodes))
	for _, n := range r.nodes {
		nodes = append(nodes, n)
	}
	edges := make([]EdgeType, 0, len(r.edges))
	for _, e := range r.edges {
		edges = append(edges, e)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Name < nodes[j].Name })
	sort.Slice(edges, func(i, j int) bool { return edges[i].Name < edges[j].Name })
	return nodes, edges
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

var builtinNodes = []NodeType{
	{Name: "Block", Version: 1, Description: "設計單位，可以一層層往下拆"},
	{Name: "Contract", Version: 1, Description: "有版本的介面規格，由提供方擁有"},
	{Name: "Definition", Version: 1, Description: "名詞表裡的一個名詞"},
	{Name: "Decision", Version: 1, Description: "工程決策與理由"},
	{Name: "Constraint", Version: 1, Description: "工程限制"},
	{Name: "FutureDirection", Version: 1, Description: "未來方向，做架構決策時要提醒"},
	{Name: "Note", Version: 1, Description: "AI 的未確認筆記"},
	{Name: "Artifact", Version: 1, Description: "外部對象（程式碼、文件、資料庫），由 Resolver 解析"},
	{Name: "Request", Version: 1, Description: "使用者提出的原始意圖，保留原話"},
	{Name: "ChangeSet", Version: 1, Description: "分析 Request 之後的變更提案與施工結果"},
	{Name: "Question", Version: 1, Description: "問題式確認：Decision Required、Blueprint Gap、需要你決定的事"},
	{Name: "Parameter", Version: 1, Description: "功能的可調整設定（色系、物理屬性、數值…），對應到程式碼裡的一個值"},
	{Name: "Document", Version: 1, Description: "工作文檔：先問答釐清再寫，才開始作業；每個版本都記在紀錄裡（spec 7）"},
	{Name: "Verification", Version: 1, Description: "驗證：施工完成後你可以親自驗證的方式（指令、服務、步驟），一鍵執行（spec 28）"},
}

var memoryTargets = []string{"Block", "Contract", "Artifact"}

var builtinEdges = []EdgeType{
	{Name: "contains", Version: 1, Description: "Block 的上下層", From: []string{"Block"}, To: []string{"Block"}},
	{Name: "depends_on", Version: 1, Description: "施工依賴，決定層級與施工順序", From: []string{"Block"}, To: []string{"Block"}, Layering: true},
	{Name: "uses_at_runtime", Version: 1, Description: "執行時依賴", From: []string{"Block"}, To: []string{"Block"}},
	{Name: "calls", Version: 1, Description: "A 呼叫 B，或用事件、共用資料把資料交給 B（檢視解開的關聯；via、data）", From: []string{"Block"}, To: []string{"Block"}},
	{Name: "provides", Version: 1, Description: "Block 提供某個 Contract", From: []string{"Block"}, To: []string{"Contract"}},
	{Name: "consumes", Version: 1, Description: "Block 使用某個 Contract", From: []string{"Block"}, To: []string{"Contract"}},
	{Name: "binds", Version: 1, Description: "Block 對應到哪些 Artifact", From: []string{"Block"}, To: []string{"Artifact"}},
	{Name: "shares", Version: 1, Description: "共用的 Artifact，變更逐段歸屬", From: []string{"Block"}, To: []string{"Artifact"}},
	{Name: "defines", Version: 1, Description: "名詞用在哪個節點", From: []string{"Definition"}},
	{Name: "constrains", Version: 1, Description: "限制掛在哪個節點", From: []string{"Constraint"}, To: memoryTargets},
	{Name: "decided_by", Version: 1, Description: "節點由哪個決策決定", To: []string{"Decision"}},
	{Name: "anticipates", Version: 1, Description: "未來方向會影響哪個節點", From: []string{"FutureDirection"}, To: memoryTargets},
	{Name: "about", Version: 1, Description: "筆記與哪個節點有關", From: []string{"Note"}},
	{Name: "proposes", Version: 1, Description: "ChangeSet 回應哪個 Request", From: []string{"ChangeSet"}, To: []string{"Request"}},
	{Name: "affects", Version: 1, Description: "ChangeSet 要修改哪個積木", From: []string{"ChangeSet"}, To: []string{"Block"}},
	{Name: "asks_about", Version: 1, Description: "問題與哪個節點有關", From: []string{"Question"}},
	{Name: "configures", Version: 1, Description: "參數屬於哪個功能", From: []string{"Parameter"}, To: []string{"Block"}},
	{Name: "documents", Version: 1, Description: "工作文檔寫到哪些積木", From: []string{"Document"}, To: []string{"Block"}},
	{Name: "verifies", Version: 1, Description: "驗證屬於哪次施工", From: []string{"Verification"}, To: []string{"ChangeSet"}},
}
