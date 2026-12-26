//go:build race

package consensus

// raceDetector tells the tests that measure speed that the race detector is on. It slows a
// node down many times over, which says nothing of the node.
const raceDetector = true
