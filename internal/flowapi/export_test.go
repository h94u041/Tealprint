package flowapi

import (
	"time"

	"tealprint/internal/live"
)

// ForgetTails lets go of this run's tails, as a restart does.
func ForgetTails() { tails = live.New() }

// SetPlanLimit shortens how long planning may take; the returned func restores it.
func SetPlanLimit(d time.Duration) (restore func()) {
	old := planLimit
	planLimit = d
	return func() { planLimit = old }
}
