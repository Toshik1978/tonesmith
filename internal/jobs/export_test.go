package jobs

import "github.com/riverqueue/river"

// RiverConfig returns what New configures River with, so that a test can hasten one of its schedules.
func RiverConfig(cfg Config) *river.Config { return riverConfig(cfg) }
