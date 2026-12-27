package jobs

import "github.com/riverqueue/river"

// RiverConfig returns what New configures River with, so that a test can hasten one of its schedules.
func RiverConfig(cfg Config) *river.Config { return riverConfig(cfg) }

// AfterReadForTest makes w call f after it has read a batch and before it rewrites it.
func AfterReadForTest(w *ReencryptWorker, f func()) { w.afterRead = f }

// ReencryptJobFor returns the job a worker like w would be given by an instance that has the same primary key.
func ReencryptJobFor(w *ReencryptWorker) *river.Job[ReencryptArgs] {
	return &river.Job[ReencryptArgs]{Args: ReencryptArgs{PrimaryKeyID: w.keyring.Primary()}}
}
