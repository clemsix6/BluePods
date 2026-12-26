//go:build !race

package consensus

// raceDetector tells the tests that measure speed whether the race detector is on.
const raceDetector = false
