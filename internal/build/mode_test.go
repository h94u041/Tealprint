package build_test

import (
	"testing"

	"tealprint/internal/build"
	"tealprint/internal/hands"
)

// The permission mode is read when it is needed: switching it during a
// construction holds from the builder's next step (item 2).
func TestModeChangesDuringConstruction(t *testing.T) {
	mode := hands.ModeDefault
	p := build.Project{Hands: hands.Settings{Mode: hands.ModeBypass}, Mode: func() string { return mode }}
	if why := build.ReadOnly(p); why != "" {
		t.Fatalf("default mode is read-only: %q", why)
	}
	mode = hands.ModePlan
	if why := build.ReadOnly(p); why == "" {
		t.Fatal("the read-only mode lets files change")
	}
	// Without a live mode, the settings' mode holds.
	if why := build.ReadOnly(build.Project{Hands: hands.Settings{Mode: hands.ModePlan}}); why == "" {
		t.Fatal("the settings' read-only mode was ignored")
	}
}
