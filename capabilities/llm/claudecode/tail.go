package claudecode

import (
	"encoding/json"
	"strings"

	"tealprint/internal/llm"
)

// Tail turns Claude Code's stream-json lines into the pieces of the tail
// (spec 23): every line as it is (raw), and the model's thinking, reply and
// tool calls token by token from the partial messages. Without partial
// messages (an older Claude Code) the whole messages give them instead;
// tool results come from the tool turns Claude Code runs itself.
type Tail struct{ partial bool }

// Pieces is what one line gives; the first piece carries the line.
func (t *Tail) Pieces(line []byte) []llm.Piece {
	var m struct {
		Type  string `json:"type"`
		Event struct {
			Type         string `json:"type"`
			ContentBlock struct {
				Type string `json:"type"`
				Name string `json:"name"`
			} `json:"content_block"`
			Delta struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				Thinking    string `json:"thinking"`
				PartialJSON string `json:"partial_json"`
			} `json:"delta"`
		} `json:"event"`
		Message struct {
			Content []struct {
				Type     string          `json:"type"`
				Text     string          `json:"text"`
				Thinking string          `json:"thinking"`
				Name     string          `json:"name"`
				Input    json.RawMessage `json:"input"`
				Content  json.RawMessage `json:"content"`
				IsError  bool            `json:"is_error"`
			} `json:"content"`
		} `json:"message"`
	}
	raw := string(line)
	if json.Unmarshal(line, &m) != nil {
		return []llm.Piece{{Raw: raw}}
	}
	var out []llm.Piece
	switch m.Type {
	case "stream_event":
		t.partial = true
		ev := m.Event
		switch ev.Type {
		case "content_block_start":
			switch ev.ContentBlock.Type {
			case "thinking", "redacted_thinking":
				out = append(out, llm.Piece{Kind: llm.PieceThinking})
			case "text":
				out = append(out, llm.Piece{Kind: llm.PieceText})
			case "tool_use", "server_tool_use", "mcp_tool_use":
				out = append(out, llm.Piece{Kind: llm.PieceTool, Text: ev.ContentBlock.Name + " "})
			}
		case "content_block_delta":
			switch ev.Delta.Type {
			case "text_delta":
				out = append(out, llm.Piece{Kind: llm.PieceText, Text: ev.Delta.Text, Delta: true})
			case "thinking_delta":
				out = append(out, llm.Piece{Kind: llm.PieceThinking, Text: ev.Delta.Thinking, Delta: true})
			case "input_json_delta":
				out = append(out, llm.Piece{Kind: llm.PieceTool, Text: ev.Delta.PartialJSON, Delta: true})
			}
		}
	case "assistant":
		if t.partial {
			break // its pieces came already
		}
		for _, c := range m.Message.Content {
			switch c.Type {
			case "thinking":
				out = append(out, llm.Piece{Kind: llm.PieceThinking, Text: c.Thinking})
			case "text":
				out = append(out, llm.Piece{Kind: llm.PieceText, Text: c.Text})
			case "tool_use":
				out = append(out, llm.Piece{Kind: llm.PieceTool, Text: c.Name + " " + string(c.Input)})
			}
		}
	case "user":
		for _, c := range m.Message.Content {
			if c.Type != "tool_result" {
				continue
			}
			text := resultText(c.Content)
			if c.IsError {
				text = "（錯誤）" + text
			}
			out = append(out, llm.Piece{Kind: llm.PieceResult, Text: text})
		}
	}
	if len(out) == 0 {
		return []llm.Piece{{Raw: raw}}
	}
	out[0].Raw = raw
	return out
}

// resultText is a tool result's text: a string, or text parts.
func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	json.Unmarshal(raw, &parts)
	var b strings.Builder
	for _, p := range parts {
		if p.Type == "text" {
			b.WriteString(p.Text)
		} else if p.Type != "" {
			b.WriteString("［" + p.Type + "］")
		}
	}
	return b.String()
}
