package verify

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

// readable turns what a program wrote into text you can read. Most write UTF-8 and come
// through as they are. Some write in the code page of the console (PowerShell and cmd
// on a Traditional Chinese Windows write Big5), and one run can hold both, so each line
// is looked at by itself. cut says the beginning was thrown away.
func readable(b []byte, cut bool) string {
	if cut {
		for i := 0; i < 3 && len(b) > 0 && !utf8.RuneStart(b[0]); i++ {
			b = b[1:]
		}
	}
	b = withoutCutEnd(b)
	if utf8.Valid(b) {
		return string(b)
	}
	var out strings.Builder
	out.Grow(len(b))
	for _, line := range bytes.SplitAfter(b, []byte("\n")) {
		if utf8.Valid(line) {
			out.Write(line)
		} else if text, ok := fromConsole(line); ok {
			out.WriteString(text)
		} else {
			out.WriteString(strings.ToValidUTF8(string(line), ""))
		}
	}
	return out.String()
}

// withoutCutEnd drops a UTF-8 character that is still being written. A last line that
// is not UTF-8 at all is left alone: its last bytes are not a beginning of anything.
func withoutCutEnd(b []byte) []byte {
	for i := len(b) - 1; i >= 0 && i >= len(b)-3; i-- {
		if !utf8.RuneStart(b[i]) {
			continue
		}
		if !utf8.FullRune(b[i:]) && utf8.Valid(b[bytes.LastIndexByte(b[:i], '\n')+1:i]) {
			return b[:i]
		}
		break
	}
	return b
}
