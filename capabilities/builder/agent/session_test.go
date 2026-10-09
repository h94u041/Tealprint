package agent_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tealprint/capabilities/builder/agent"
	"tealprint/internal/build"
	"tealprint/internal/llm"
)

// A construction is a session: the user talks, tunes and answers while it works.
func TestSessionControls(t *testing.T) {
	root := t.TempDir()
	png := []byte{0x89, 'P', 'N', 'G', 1, 2, 3}
	os.WriteFile(filepath.Join(root, "logo.png"), png, 0o644)

	m := &script{turns: []llm.Response{
		turn(call("1", "read_file", map[string]any{"path": "logo.png"})),
		turn(call("2", "ask_user", map[string]any{"text": "要哪個藍？", "options": []string{"天藍", "深藍"}})),
		{Text: "好了"},
		{Text: "測試也加了"},
	}}
	// What the user does before call k (k = calls made so far).
	inbox := map[int][]llm.Message{
		1: {{Role: "user", Text: "顏色改用藍色", Images: []llm.Image{{MediaType: "image/png", Data: png}}}},
		3: {{Role: "user", Text: "再加一個測試"}}, // arrives as the builder is about to stop
	}
	var asked []build.Ask
	job := build.Job{
		Root: root, Prompt: "做 logo", Blocks: blocks,
		Inbox: func() []llm.Message {
			k := len(m.seen)
			said := inbox[k]
			delete(inbox, k)
			return said
		},
		Tuning: func() (string, string) {
			if len(m.seen) >= 2 {
				return "max", "claude-sonnet-5-5"
			}
			return "", ""
		},
		Ask: func(_ context.Context, q build.Ask) (string, error) {
			asked = append(asked, q)
			return "藍色", nil
		},
	}
	var actions []build.Action
	out, err := (&agent.Builder{LLM: m}).Build(context.Background(), job, func(a build.Action) { actions = append(actions, a) })
	if err != nil {
		t.Fatal(err)
	}

	// The picture went to the model as a picture.
	results := m.seen[1].Messages[len(m.seen[1].Messages)-1]
	if len(results.Results) != 1 || len(results.Results[0].Images) != 1 || results.Results[0].Images[0].MediaType != "image/png" {
		t.Fatalf("read_file of an image = %+v", results.Results)
	}
	// What the user said joined the next user turn, picture included.
	if !strings.Contains(results.Text, "【使用者在施工中說】顏色改用藍色") || len(results.Images) != 1 {
		t.Errorf("the user's words = %q (%d images)", results.Text, len(results.Images))
	}
	// Tuning took effect from the next turn.
	if m.seen[0].Effort != "high" || m.seen[2].Effort != "max" || m.seen[2].Model != "claude-sonnet-5-5" {
		t.Errorf("effort/model = %s %s / %s %s", m.seen[0].Effort, m.seen[0].Model, m.seen[2].Effort, m.seen[2].Model)
	}
	// The question waited for an answer that went back to the model.
	if len(asked) != 1 || asked[0].Text != "要哪個藍？" {
		t.Fatalf("asked = %+v", asked)
	}
	if r := m.seen[2].Messages[len(m.seen[2].Messages)-1].Results[0]; r.Content != "使用者回答：藍色" {
		t.Errorf("answer = %q", r.Content)
	}
	// A message that arrived as the builder was about to stop kept it going.
	if out.Summary != "測試也加了" || len(m.seen) != 4 {
		t.Errorf("outcome %q after %d calls", out.Summary, len(m.seen))
	}
	if last := m.seen[3].Messages[len(m.seen[3].Messages)-1]; last.Role != "user" || !strings.Contains(last.Text, "再加一個測試") {
		t.Errorf("late message = %+v", last)
	}
	usage, images := 0, 0
	for _, a := range actions {
		if a.Kind == "usage" {
			usage++
		}
		images += len(a.Images)
	}
	if usage != 4 || images != 1 {
		t.Errorf("usage reports = %d, images shown = %d", usage, images)
	}
}
