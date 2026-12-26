package recent

import (
	"math"
	"slices"
)

const (
	// curvePoints is the number of points of the curve.
	curvePoints = 30

	// curveStep is the network time one point covers, in milliseconds.
	curveStep = 30_000

	// maxSamples bounds the times to final one point keeps for its median.
	maxSamples = 1_024

	// absent stands for a median nothing was measured for.
	absent = -1
)

// CurvePoint is what was decided over one step of network time.
type CurvePoint struct {
	At       int64  // At is when the step starts, in Unix milliseconds of network time
	Rounds   uint32 // Rounds counts the rounds decided
	Executed uint32 // Executed counts the transactions decided and not refused
	Refused  uint32 // Refused counts the transactions refused
	Final    int32  // Final is the median time to final in milliseconds, -1 when nothing was measured
}

// cell is one place of a timeline, reused for a later step once its own is too old.
type cell struct {
	step   int64      // step is the number of the step it holds
	point  CurvePoint // point is what was decided over that step
	finals []int32    // finals holds in order the times to final measured over that step
}

// timeline holds the last steps of network time in fixed storage. A step nothing was
// decided in has no cell, so a long stop costs nothing and reads as empty points.
type timeline struct {
	length int64  // length is the network time of a step, in milliseconds
	cells  []cell // cells holds step n at n modulo their number
	first  int64  // first is the first step recorded
	last   int64  // last is the latest step recorded
}

// newTimeline returns an empty timeline of count steps.
func newTimeline(count int, length int64) *timeline {
	t := &timeline{length: length, cells: make([]cell, count), first: math.MaxInt64}
	for i := range t.cells {
		t.cells[i].step = -1
	}

	return t
}

// add records one decided round at a network time, which never goes back.
func (t *timeline) add(clock int64, executed, refused uint32, finals []int32) {
	step := clock / t.length
	t.first, t.last = min(t.first, step), step

	c := &t.cells[step%int64(len(t.cells))]
	if c.step != step {
		*c = cell{step: step, finals: c.finals[:0]}
		c.point = CurvePoint{At: step * t.length, Final: absent}
	}

	c.point.Rounds++
	c.point.Executed += executed
	c.point.Refused += refused

	for _, final := range finals {
		c.sample(final)
	}
}

// sample adds a time to final to the median of the cell.
func (c *cell) sample(final int32) {
	if len(c.finals) >= maxSamples {
		return
	}

	i, _ := slices.BinarySearch(c.finals, final)
	c.finals = slices.Insert(c.finals, i, final)
	c.point.Final = c.finals[len(c.finals)/2]
}

// points returns the steps up to the latest, oldest first. It gives none from before the
// first one recorded, and an empty point for a step nothing was decided in.
func (t *timeline) points() []CurvePoint {
	oldest := max(t.first, t.last-int64(len(t.cells))+1)
	if oldest > t.last {
		return nil
	}

	points := make([]CurvePoint, 0, t.last-oldest+1)
	for step := oldest; step <= t.last; step++ {
		point := CurvePoint{At: step * t.length, Final: absent}
		if c := &t.cells[step%int64(len(t.cells))]; c.step == step {
			point = c.point
		}
		points = append(points, point)
	}

	return points
}
