package flowapi

import "testing"

// A real run left src/store.js unmatched and the notice did not say so: silence read
// as if every file had been accounted for.
func TestLeftOverSaysWhichFiles(t *testing.T) {
	if got := leftOver(nil); got != "" {
		t.Fatalf("nothing left, nothing to say: %q", got)
	}
	if got, want := leftOver([]string{"src/store.js"}), "它沒有提到 1 個檔案：src/store.js。"; got != want {
		t.Fatalf("%q", got)
	}
	many := []string{"a", "b", "c", "d", "e", "f", "g"}
	if got, want := leftOver(many), "它沒有提到 7 個檔案：a、b、c、d、e 等。"; got != want {
		t.Fatalf("%q", got)
	}
}
