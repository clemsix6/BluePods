package scenarios

import (
	"testing"
	"time"

	"BluePods/test/harness"
)

// TestScenarioCopies4 keeps the logs of a quiet cluster of four.
func TestScenarioCopies4(t *testing.T) { keepQuietLogs(t, 4) }

// TestScenarioCopies10 keeps the logs of a quiet cluster of ten.
func TestScenarioCopies10(t *testing.T) { keepQuietLogs(t, 10) }

// TestScenarioCopies20 keeps the logs of a quiet cluster of twenty.
func TestScenarioCopies20(t *testing.T) { keepQuietLogs(t, 20) }

// keepQuietLogs leaves a cluster alone long enough to count what its nodes receive, then
// fails: the logs of a green scenario are not kept.
func keepQuietLogs(t *testing.T, size int) {
	if testing.Short() {
		t.Skip("scenario")
	}

	harness.NewCluster(t, size)
	time.Sleep(90 * time.Second)
	t.Error("the logs are the result: read them")
}
