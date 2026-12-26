package scenarios

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"BluePods/test/harness"
)

const (
	// trafficWindowRounds is how many rounds of an idle network are measured: enough
	// for the random choice of peers to average out.
	trafficWindowRounds = 60

	// trafficSetupTimeout bounds the wait for the measured rounds to go by, on a
	// machine that runs every node of the largest cluster at once.
	trafficSetupTimeout = 5 * time.Minute

	// maxVertexCopies is how many times a node may receive the same vertex on
	// average. Every copy past the first is bandwidth spent on nothing, and it grows
	// with the square of the number of validators. A change that relays more fails
	// here; one that relays less should lower this bound.
	maxVertexCopies = 12
)

// vertexTraffic is what one node received during a window of an idle network.
type vertexTraffic struct {
	messages int // messages is how many one-way messages arrived, all of them vertices when nothing is submitted
	bytes    int // bytes is their total size, without what the transport adds
	vertices int // vertices is how many different vertices they carried
}

// copies returns how many times each vertex was received on average.
func (v vertexTraffic) copies() float64 {
	return float64(v.messages) / float64(v.vertices)
}

// logLine is the part of a node's log line this measure reads.
type logLine struct {
	Time     time.Time `json:"time"`     // Time is when the node wrote the line
	Msg      string    `json:"msg"`      // Msg names what happened
	Bytes    int       `json:"bytes"`    // Bytes is the size of a received message
	Round    uint64    `json:"round"`    // Round is the round of a received vertex
	Producer string    `json:"producer"` // Producer is who made the received vertex
}

// TestScenarioVertexTraffic4 measures what an idle network of 4 costs each of its
// nodes. One scenario per size, so that each has a machine to itself on GitHub and no
// cluster weighs on the figures of another.
func TestScenarioVertexTraffic4(t *testing.T) {
	measureIdleTraffic(t, 4)
}

// TestScenarioVertexTraffic10 is the same measure with 10 nodes.
func TestScenarioVertexTraffic10(t *testing.T) {
	measureIdleTraffic(t, 10)
}

// TestScenarioVertexTraffic20 is the same measure with 20 nodes, more than a relay
// has peers to pick: past that size, the number of copies stops growing.
func TestScenarioVertexTraffic20(t *testing.T) {
	measureIdleTraffic(t, 20)
}

// measureIdleTraffic lets a window of rounds go by without submitting anything, then
// reports how many copies of each vertex reached every node and how many bytes. The
// figures are logged; only the number of copies is bounded.
func measureIdleTraffic(t *testing.T, size int) {
	t.Helper()

	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, size)

	ctx, cancel := context.WithTimeout(context.Background(), trafficSetupTimeout)
	defer cancel()

	first := productionFrontier(t, c, 0)
	start := time.Now()
	waitFrontier(ctx, t, c, first+trafficWindowRounds)
	end := time.Now()

	rounds := productionFrontier(t, c, 0) - first
	seconds := end.Sub(start).Seconds()

	var total vertexTraffic
	for _, n := range c.Nodes() {
		seen := readTraffic(ctx, t, n, start, end)
		if seen.vertices < trafficWindowRounds {
			t.Fatalf("node %d received %d different vertices over %d rounds", n.Index, seen.vertices, rounds)
		}

		if seen.copies() > maxVertexCopies {
			t.Errorf("node %d received each vertex %.1f times, more than %d", n.Index, seen.copies(), maxVertexCopies)
		}

		total.messages += seen.messages
		total.bytes += seen.bytes
		total.vertices += seen.vertices
	}

	nodes := float64(len(c.Nodes()))
	t.Logf("measured: %d nodes, %.1f rounds/s, %.1f copies of each vertex, %.0f bytes per vertex, %.0f KB/s received per node",
		len(c.Nodes()), float64(rounds)/seconds, total.copies(),
		float64(total.bytes)/float64(total.messages), float64(total.bytes)/nodes/seconds/1000)
}

// waitFrontier waits for node 0 to build at the given round.
func waitFrontier(ctx context.Context, t *testing.T, c *harness.Cluster, round uint64) {
	t.Helper()

	for productionFrontier(t, c, 0) < round {
		select {
		case <-ctx.Done():
			c.Dump(t)
			t.Fatalf("round %d never reached", round)
		case <-time.After(eventPollInterval):
		}
	}
}

// readTraffic sums what a node logged between two instants. The log reaches its file
// a little after the fact, so it is read again until a line later than the window
// shows that the window is complete.
func readTraffic(ctx context.Context, t *testing.T, n *harness.Node, start, end time.Time) vertexTraffic {
	t.Helper()

	for {
		seen, complete, err := scanTraffic(filepath.Join(n.Dir, "stdout.log"), start, end)
		requireNoErr(t, err)

		if complete {
			return seen
		}

		select {
		case <-ctx.Done():
			t.Fatalf("node %d logged nothing after the window", n.Index)
		case <-time.After(eventPollInterval):
		}
	}
}

// scanTraffic reads a node's log once. It reports whether it went past the window.
func scanTraffic(path string, start, end time.Time) (vertexTraffic, bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return vertexTraffic{}, false, fmt.Errorf("open the node's log:\n%w", err)
	}
	defer file.Close()

	var seen vertexTraffic
	vertices := make(map[string]struct{})
	reader := bufio.NewReader(file)

	for {
		raw, err := reader.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return seen, false, nil
		}
		if err != nil {
			return vertexTraffic{}, false, fmt.Errorf("read the node's log:\n%w", err)
		}

		var line logLine
		if json.Unmarshal(raw, &line) != nil || line.Time.Before(start) {
			continue
		}

		if line.Time.After(end) {
			seen.vertices = len(vertices)
			return seen, true, nil
		}

		switch line.Msg {
		case "uni data received":
			seen.messages++
			seen.bytes += line.Bytes
		case "received vertex":
			vertices[fmt.Sprintf("%d/%s", line.Round, line.Producer)] = struct{}{}
		}
	}
}
