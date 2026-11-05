package llm

import (
	"context"
	"fmt"
	"strings"
)

// A Tap watches model calls as they happen (spec 23): what TealPrint sent,
// and what the model produces, piece by piece — the tail of the
// interaction. A call's context carries it; the gateway begins and ends each
// call on it, and services that stream give it their pieces as they come.
// Keys never reach it: what is sent and the services' own lines carry none.
type Tap interface {
	Begin(c Call)
	Piece(p Piece)
	End(resp Response, err error)
}

// Call is a model call starting.
type Call struct {
	Task     string `json:"task,omitempty"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	// Sent is what TealPrint sends this time: the start of a conversation
	// (system prompt and messages), or what came after the model's last turn
	// (tool results, new messages).
	Sent string `json:"sent,omitempty"`
}

// What a piece is.
const (
	PieceSent     = "sent"     // what TealPrint sent
	PieceThinking = "thinking" // the model thinking
	PieceText     = "text"     // the model's reply
	PieceTool     = "tool"     // a tool the model calls: its name, then its input
	PieceResult   = "result"   // a tool's result, for services that run tools themselves
	PieceDone     = "done"     // the call ended (usage)
	PieceError    = "error"    // the call failed
)

// Piece is part of a call's exchange. A Delta piece continues the previous
// piece of the same kind (a token of the reply); a piece that is not starts
// a new one. Raw is the service's own line (the raw stream); a piece with
// no Kind is only that.
type Piece struct {
	Kind  string `json:"kind,omitempty"`
	Text  string `json:"text,omitempty"`
	Delta bool   `json:"delta,omitempty"`
	Raw   string `json:"raw,omitempty"`
}

// A Forker gives each call its own tap, so calls made side by side keep
// their pieces apart; the gateway forks the tap for every call.
type Forker interface {
	Fork() Tap
}

type tapKey struct{}

// WithTap is ctx with calls going to t.
func WithTap(ctx context.Context, t Tap) context.Context {
	return context.WithValue(ctx, tapKey{}, t)
}

// TapOf is the tap of ctx; without one, a tap that keeps nothing.
func TapOf(ctx context.Context) Tap {
	if t, ok := ctx.Value(tapKey{}).(Tap); ok && t != nil {
		return t
	}
	return noTap{}
}

type noTap struct{}

func (noTap) Begin(Call)          {}
func (noTap) Piece(Piece)         {}
func (noTap) End(Response, error) {}

// Sent is what a request sends this time: the whole start of a
// conversation, or only what came after the model's last turn.
func Sent(req Request) string {
	start := 0
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == "assistant" {
			start = i + 1
			break
		}
	}
	names := map[string]string{} // tool call -> tool
	for _, m := range req.Messages {
		for _, c := range m.ToolCalls {
			names[c.ID] = c.Name
		}
	}
	var b strings.Builder
	if start == 0 && req.System != "" {
		b.WriteString("［系統提示］\n" + req.System + "\n\n")
	}
	if c := req.Conversation; c != nil && strings.TrimSpace(c.Resume) != "" {
		b.WriteString("［上次之後的變動］\n" + strings.TrimSpace(c.Resume) + "\n\n")
	}
	for _, m := range req.Messages[start:] {
		for _, r := range m.Results {
			name := names[r.CallID]
			if name == "" {
				name = r.CallID
			}
			state := ""
			if r.IsError {
				state = "（錯誤）"
			}
			fmt.Fprintf(&b, "［工具結果 %s%s］\n%s\n\n", name, state, r.Content)
		}
		if len(m.Images) > 0 {
			fmt.Fprintf(&b, "［圖片 %d 張］\n", len(m.Images))
		}
		if m.Text != "" {
			b.WriteString(m.Text + "\n\n")
		}
	}
	return strings.TrimSpace(b.String())
}
