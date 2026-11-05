package codexcli_test

import (
	"slices"
	"testing"

	"tealprint/capabilities/llm/codexcli"
)

func TestParse(t *testing.T) {
	raw := []byte(`{"type":"thread.started","thread_id":"t1"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"i0","type":"reasoning","text":"想一下"}}
{"type":"item.completed","item":{"id":"i1","type":"agent_message","text":"  {\"ok\":true}  "}}
{"type":"turn.completed","usage":{"input_tokens":1200,"cached_input_tokens":200,"output_tokens":30}}
`)
	resp, err := codexcli.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != `{"ok":true}` || resp.Usage.InputTokens != 1000 || resp.Usage.CacheRead != 200 || resp.Usage.OutputTokens != 30 || resp.Billing == "" {
		t.Fatalf("parsed %+v", resp)
	}

	if _, err := codexcli.Parse([]byte(`{"type":"turn.failed","error":{"message":"You've hit your usage limit"}}`)); err == nil {
		t.Fatal("a failed turn was not an error")
	}
	if _, err := codexcli.Parse([]byte("not json")); err == nil {
		t.Fatal("unreadable output was not an error")
	}
}

func TestArgsReadOnly(t *testing.T) {
	args := codexcli.Args("gpt-6.1-sol", "last.txt")
	for _, want := range []string{"exec", "--json", "read-only", "--output-last-message", "-m", "gpt-6.1-sol"} {
		if !slices.Contains(args, want) {
			t.Errorf("args %q lack %q", args, want)
		}
	}
	if args[len(args)-1] != "-" {
		t.Errorf("the prompt is not read from standard input: %q", args)
	}
}
