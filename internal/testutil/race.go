package testutil

import "testing"

// SkipWithRaceDetector leaves the test to a run without the race detector, which scripts/go-plain-tests.sh makes after
// every run with it. It is for a test that holds the service to a limit with a very large input: the detector makes it
// many times slower and finds nothing in it, as long as smaller tests run the same code with the detector on. Call it
// as the first statement of the test function, by which the script finds the test.
func SkipWithRaceDetector(tb testing.TB) {
	tb.Helper()

	if raceDetector {
		tb.Skip("it runs without the race detector: scripts/go-plain-tests.sh")
	}
}
