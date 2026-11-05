package build_test

import (
	"context"
	"strings"
	"testing"

	"tealprint/internal/build"
	"tealprint/internal/llm"
)

type said struct {
	text string
	req  llm.Request
}

func (s *said) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	s.req = req
	return llm.Response{Text: s.text}, nil
}

func TestAIDeciderAnswersFromTheOptions(t *testing.T) {
	m := &said{text: `{"answer": "允許這一次", "reason": "安裝官方套件"}`}
	d, err := build.AIDecider(m)(context.Background(), build.DecisionAsk{Point: build.PointCommand, Text: "施工者想執行：npm install three", Options: []string{"允許這一次", "不允許"}, Context: "目標：3D 方塊"})
	if err != nil || d.Answer != "允許這一次" || d.Reason == "" {
		t.Fatalf("%+v %v", d, err)
	}
	enum, _ := m.req.Schema["properties"].(map[string]any)["answer"].(map[string]any)["enum"].([]string)
	if len(enum) != 2 || !strings.Contains(m.req.Messages[0].Text, "npm install three") || !strings.Contains(m.req.Messages[0].Text, "3D 方塊") {
		t.Fatalf("request: %+v", m.req)
	}
	m.text = `{"answer": "全部都裝", "reason": "?"}`
	if _, err := build.AIDecider(m)(context.Background(), build.DecisionAsk{Text: "?", Options: []string{"允許這一次", "不允許"}}); err == nil {
		t.Fatal("an answer outside the options must not count")
	}
}
