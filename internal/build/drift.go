package build

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"tealprint/internal/drift"
	"tealprint/internal/engine"
	"tealprint/internal/events"
	"tealprint/internal/graph"
	"tealprint/internal/ids"
)

// Origins of blocks TealPrint made for code that is not on the blueprint (spec 9).
const (
	OriginUnowned     = "unowned"      // one folder (or loose files) of such code
	OriginUnownedArea = "unowned-area" // the area that holds them
	// Files that are not code (settings, documents, other files) go into
	// default blocks by kind under one area: everything belongs to a block.
	OriginDefault     = "default"
	OriginDefaultArea = "default-area"
)

// defaultBlocks name the default blocks for files that are not code, by kind.
var defaultBlocks = map[string][2]string{
	drift.KindSettings: {"設定積木", "建置、套件與工具的設定"},
	drift.KindDocs:     {"文件積木", "說明、規格與筆記"},
	drift.KindWorkDocs: {"工作文檔", "TealPrint 的工作文檔：先問答釐清再寫，才開始作業（專案總文檔與需求工作文檔）"},
	drift.KindOther:    {"其他檔案", "還沒判斷用途的檔案（例如圖片、資料）。確定不影響功能的，可以改名為「無功能影響」；找沒用或多餘的檔案時從這裡開始。"},
}

func origin(n *graph.Node) string { s, _ := n.Attrs["origin"].(string); return s }

// Adopt gives code no block owns a provisional block, one per folder, under
// an area for code that is not on the blueprint yet; files that are not code
// go into the default blocks (settings, documents, other files). It does
// nothing on an empty blueprint: drawing the first blueprint is the planner's
// job. It returns how many blocks it made.
func Adopt(ctx context.Context, p Project) (int, error) {
	if p.Scan == nil {
		return 0, nil
	}
	code, err := p.Scan()
	if err != nil {
		return 0, err
	}
	var cmds []engine.Command
	made := 0
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		area, artifacts, hasBlueprint := "", map[string]string{}, false
		defaultArea, defaults := "", map[string]string{} // kind → block
		for _, n := range g.Nodes() {
			switch {
			case n.Type == "Block" && origin(n) == OriginUnownedArea:
				area = n.ID
			case n.Type == "Block" && origin(n) == OriginDefaultArea:
				defaultArea = n.ID
			case n.Type == "Block" && origin(n) == OriginDefault:
				if kind, _ := n.Attrs["kind"].(string); kind != "" {
					defaults[kind] = n.ID
				}
			case n.Type == "Block" && origin(n) == "":
				hasBlueprint = true
			case n.Type == "Artifact":
				if path, _ := n.Attrs["path"].(string); path != "" {
					artifacts[path] = n.ID
				}
			}
		}
		if !hasBlueprint {
			return
		}
		owners := drift.Owners(g, code.Files)
		owned := map[string]bool{} // every folder that holds an owned file
		hold := func(f string) {
			for dir := filepath.ToSlash(filepath.Dir(f)); dir != "."; dir = filepath.ToSlash(filepath.Dir(dir)) {
				owned[dir] = true
			}
			owned["."] = true
		}
		var free []string
		byKind := map[string][]string{} // files that are not code, by kind
		for _, f := range code.Files {
			if _, ok := owners[f]; ok {
				hold(f)
				continue
			}
			if !drift.IsCode(f) {
				// A default block will own it file by file, so its folder is not free.
				byKind[drift.FileKind(f)] = append(byKind[drift.FileKind(f)], f)
				hold(f)
				continue
			}
			free = append(free, f)
		}
		bind := func(block, path string) {
			aid, ok := artifacts[path]
			if !ok {
				aid = ids.New()
				artifacts[path] = aid
				cmds = append(cmds, command(engine.CreateNode, 0, map[string]any{"id": aid, "type": "Artifact", "attrs": map[string]any{"name": path, "path": path, "resolver": "gocode"}}))
			}
			cmds = append(cmds, command(engine.CreateEdge, 0, map[string]any{"type": "binds", "from": block, "to": aid}))
		}

		// Files that are not code: into the default blocks, one by one.
		kinds := make([]string, 0, len(byKind))
		for k := range byKind {
			kinds = append(kinds, k)
		}
		sort.Strings(kinds)
		for _, kind := range kinds {
			if defaultArea == "" {
				defaultArea = ids.New()
				cmds = append(cmds, command(engine.CreateNode, 0, map[string]any{"id": defaultArea, "type": "Block", "attrs": map[string]any{
					"name": "專案檔案", "description": "不屬於任何功能、但專案擁有的東西：設定、文件與其他檔案。專案的一切都歸屬到積木。",
					"origin": OriginDefaultArea,
				}}))
			}
			block, ok := defaults[kind]
			if !ok {
				block = ids.New()
				defaults[kind] = block
				made++
				cmds = append(cmds,
					command(engine.CreateNode, 0, map[string]any{"id": block, "type": "Block", "attrs": map[string]any{
						"name": defaultBlocks[kind][0], "description": defaultBlocks[kind][1],
						"status": "constructed", "origin": OriginDefault, "kind": kind,
					}}),
					command(engine.CreateEdge, 0, map[string]any{"type": "contains", "from": defaultArea, "to": block}),
				)
			}
			for _, f := range byKind[kind] {
				bind(block, f)
			}
		}
		if len(free) == 0 {
			return
		}
		// Group each file under its highest folder that holds no owned file;
		// such a folder can be bound whole. Otherwise bind the files one by one.
		type group struct {
			folder string // "" for loose files
			files  []string
		}
		groups := map[string]*group{}
		for _, f := range free {
			key, whole := "", ""
			for dir := filepath.ToSlash(filepath.Dir(f)); dir != "."; dir = filepath.ToSlash(filepath.Dir(dir)) {
				if owned[dir] {
					break
				}
				whole = dir
			}
			if whole != "" {
				key = whole
			} else if d := filepath.ToSlash(filepath.Dir(f)); d != "." {
				key = d + "/*" // a folder shared with owned files
			}
			if groups[key] == nil {
				groups[key] = &group{folder: whole}
			}
			groups[key].files = append(groups[key].files, f)
		}
		keys := make([]string, 0, len(groups))
		for k := range groups {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		if area == "" {
			area = ids.New()
			cmds = append(cmds, command(engine.CreateNode, 0, map[string]any{"id": area, "type": "Block", "attrs": map[string]any{
				"name": "圖紙上沒有的程式碼", "description": "掃描時發現、積木圖上沒有的程式碼。可能是多出來的；不處理而繼續施工，就會轉成確定。",
				"origin": OriginUnownedArea,
			}}))
		}
		for _, k := range keys {
			gr := groups[k]
			name := strings.TrimSuffix(k, "/*")
			if name == "" {
				name = "根目錄"
			}
			id := ids.New()
			made++
			cmds = append(cmds,
				command(engine.CreateNode, 0, map[string]any{"id": id, "type": "Block", "attrs": map[string]any{
					"name": "未歸屬：" + name, "description": fmt.Sprintf("%d 個檔案不屬於任何積木", len(gr.files)),
					"status": "constructed", "origin": OriginUnowned,
				}}),
				command(engine.CreateEdge, 0, map[string]any{"type": "contains", "from": area, "to": id}),
			)
			if gr.folder != "" {
				bind(id, gr.folder)
			} else {
				for _, f := range gr.files {
					bind(id, f)
				}
			}
		}
	})
	if len(cmds) == 0 {
		return 0, nil
	}
	if _, err := p.Engine.Execute(ctx, events.ActorTealPrint, cmds); err != nil {
		return 0, fmt.Errorf("adopt unowned code: %w", err)
	}
	return made, nil
}

// adoptedConfirms are the commands that make every still-provisional adopted
// block definite: the user went on building without handling them (spec 9).
func adoptedConfirms(g *graph.Graph) []engine.Command {
	var cmds []engine.Command
	for _, n := range g.Nodes() {
		if o := origin(n); n.Type == "Block" && n.Provisional && (o == OriginUnowned || o == OriginUnownedArea || o == OriginDefault || o == OriginDefaultArea) {
			cmds = append(cmds, command(engine.ConfirmNode, n.Revision, map[string]any{"id": n.ID}))
		}
	}
	return cmds
}

// Resolution is how the user handles a drift finding on one block.
type Resolution struct {
	// Action: "keep" (it is a feature: confirm, optionally rename and move
	// into an area), "merge" (its code belongs to the block Into),
	// "planned" (the code does not exist yet), "bind" (the code is at Path),
	// "accept" (the file at Path as it is now belongs to the block).
	Action string `json:"action"`
	Name   string `json:"name,omitempty"`
	Into   string `json:"into,omitempty"`
	Path   string `json:"path,omitempty"`
}

// ErrResolution is a resolution that does not fit the block.
var ErrResolution = errors.New("無法處理")

// Resolve applies the user's choice for a block.
func Resolve(ctx context.Context, p Project, blockID string, r Resolution) error {
	// "accept": the code as it is now is what the block owns (a baseline mark).
	if r.Action == "accept" {
		return AcceptCurrent(ctx, p, blockID, r.Path)
	}
	var cmds []engine.Command
	var failure error
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		n, ok := g.Node(blockID)
		if !ok || n.Type != "Block" {
			failure = fmt.Errorf("%w：找不到這個積木", ErrResolution)
			return
		}
		parents := g.Parents()
		var into *graph.Node
		if r.Into != "" {
			into, ok = g.Node(r.Into)
			if !ok || into.Type != "Block" || origin(into) != "" || into.ID == blockID {
				failure = fmt.Errorf("%w：請選積木圖上的功能", ErrResolution)
				return
			}
		}
		// removeIfEmpty drops the unowned area once nothing is left in it.
		removeIfEmpty := func(leaving string) {
			area, ok := g.Node(parents[leaving])
			if !ok || origin(area) != OriginUnownedArea {
				return
			}
			for id, parent := range parents {
				if parent == area.ID && id != leaving {
					return
				}
			}
			cmds = append(cmds, command(engine.RemoveNode, area.Revision, map[string]any{"id": area.ID}))
		}

		switch r.Action {
		case "keep":
			if origin(n) != OriginUnowned {
				failure = fmt.Errorf("%w：只有圖紙上沒有的程式碼可以這樣保留", ErrResolution)
				return
			}
			name := strings.TrimSpace(r.Name)
			if name == "" {
				name = strings.TrimPrefix(fmt.Sprint(n.Attrs["name"]), "未歸屬：")
			}
			// The user's update makes it definite; it leaves the unowned area,
			// into the chosen area or as an area of its own.
			cmds = append(cmds, command(engine.UpdateNode, n.Revision, map[string]any{"id": n.ID, "attrs": map[string]any{"name": name, "origin": nil}}))
			for _, e := range g.Edges() {
				if e.Type == "contains" && e.To == n.ID {
					cmds = append(cmds, command(engine.RemoveEdge, 0, map[string]any{"id": e.ID}))
				}
			}
			if into != nil {
				cmds = append(cmds, command(engine.CreateEdge, 0, map[string]any{"type": "contains", "from": into.ID, "to": n.ID}))
			}
			removeIfEmpty(n.ID)

		case "merge":
			if origin(n) != OriginUnowned || into == nil {
				failure = fmt.Errorf("%w：請選要歸併到哪個功能", ErrResolution)
				return
			}
			for _, e := range g.Edges() {
				if e.Type == "binds" && e.From == n.ID {
					cmds = append(cmds, command(engine.CreateEdge, 0, map[string]any{"type": "binds", "from": into.ID, "to": e.To}))
				}
			}
			cmds = append(cmds, command(engine.RemoveNode, n.Revision, map[string]any{"id": n.ID}))
			removeIfEmpty(n.ID)

		case "planned":
			if origin(n) != "" {
				failure = fmt.Errorf("%w：這個積木代表已經存在的程式碼", ErrResolution)
				return
			}
			cmds = append(cmds, command(engine.UpdateNode, n.Revision, map[string]any{"id": n.ID, "attrs": map[string]any{"status": "planned", "missing": nil}}))

		case "bind":
			path := strings.Trim(filepath.ToSlash(strings.TrimSpace(r.Path)), "/")
			if path == "" || strings.Contains(path, "..") || filepath.IsAbs(r.Path) {
				failure = fmt.Errorf("%w：請填專案裡的路徑，例如 src/combat", ErrResolution)
				return
			}
			if _, err := os.Stat(filepath.Join(p.Root, filepath.FromSlash(path))); err != nil {
				failure = fmt.Errorf("%w：專案裡沒有 %s", ErrResolution, path)
				return
			}
			aid := ""
			for _, a := range g.Nodes() {
				if a.Type == "Artifact" && a.Attrs["path"] == path {
					aid = a.ID
				}
			}
			if aid == "" {
				aid = ids.New()
				cmds = append(cmds, command(engine.CreateNode, 0, map[string]any{"id": aid, "type": "Artifact", "attrs": map[string]any{"name": path, "path": path, "resolver": "gocode"}}))
			}
			cmds = append(cmds, command(engine.CreateEdge, 0, map[string]any{"type": "binds", "from": n.ID, "to": aid}))

		default:
			failure = fmt.Errorf("%w：不認得的處理方式 %q", ErrResolution, r.Action)
		}
	})
	if failure != nil {
		return failure
	}
	_, err := p.Engine.Execute(ctx, events.ActorUser, cmds)
	return err
}
