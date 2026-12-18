package verify

import (
	"strings"
	"testing"
)

func TestUTF8ComesThroughAsItIs(t *testing.T) {
	if got := readable([]byte("合計 1220\n"), false); got != "合計 1220\n" {
		t.Fatalf("got %q", got)
	}
}

// The output is looked at while it is being written, and only its end is kept.
func TestACutCharacterIsDropped(t *testing.T) {
	word := []byte("合計")
	if got := readable(word[:len(word)-1], false); got != "合" {
		t.Fatalf("end: got %q", got)
	}
	if got := readable(word[1:], true); got != "計" {
		t.Fatalf("beginning: got %q", got)
	}
	if got := readable(nil, true); got != "" {
		t.Fatalf("nothing: got %q", got)
	}
}

func TestTailKeepsItReadable(t *testing.T) {
	var out tail
	out.Write([]byte(strings.Repeat("字", MaxOutput)))
	got := out.String()
	if !strings.HasPrefix(got, "…（前面的輸出省略）\n字") || strings.ContainsRune(got, '�') {
		t.Fatalf("got %q…", got[:40])
	}
}
