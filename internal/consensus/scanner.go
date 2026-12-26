package consensus

import (
	"errors"

	"BluePods/internal/logger"
)

// errScanStopped ends a scan the node no longer needs.
var errScanStopped = errors.New("the node is stopping")

// ScanResult holds the result of a background object scan.
type ScanResult struct {
	NeedFetch []Hash // NeedFetch are objects this node should hold but doesn't have
	CanDrop   []Hash // CanDrop are objects this node no longer needs to hold
}

// objectScanner performs background object scanning after epoch transitions.
// It iterates all tracked objects and checks holder status against the new epoch set.
type objectScanner struct {
	tracker  *objectTracker
	isHolder func([32]byte, uint16) bool
	hasLocal func([32]byte) bool // hasLocal checks if the object exists in local state
	stop     <-chan struct{}     // stop ends the scan when closed
}

// ScanObjects creates a scanner and scans all tracked objects.
// isHolder checks if this node should hold an object.
// hasLocal checks if an object exists in local state.
// Returns objects to fetch and objects that can be dropped. Closing the DAG ends the
// scan early: it then finds nothing.
//
// It first waits for the round being committed to be complete. An epoch change calls for
// a scan from inside a round, and the objects that round created would be missed: they
// have no holder in the new epoch until this scan finds them. So a commit callback must
// start it in the background, never call it.
func (d *DAG) ScanObjects(isHolder func([32]byte, uint16) bool, hasLocal func([32]byte) bool) ScanResult {
	d.commitMu.Lock()
	d.commitMu.Unlock()

	s := &objectScanner{
		tracker:  d.tracker,
		isHolder: isHolder,
		hasLocal: hasLocal,
		stop:     d.stop,
	}

	return s.scanObjects()
}

// scanObjects iterates all tracked objects and determines what to fetch/drop.
// This runs in background after an epoch transition.
func (s *objectScanner) scanObjects() ScanResult {
	var result ScanResult
	total := 0

	err := s.tracker.each(func(entry ObjectTrackerEntry) error {
		select {
		case <-s.stop:
			return errScanStopped
		default:
		}

		total++
		isHolder := s.isHolder(entry.ID, entry.Replication)
		hasLocal := s.hasLocal != nil && s.hasLocal(entry.ID)

		if isHolder && !hasLocal {
			result.NeedFetch = append(result.NeedFetch, entry.ID)
		}

		if !isHolder && hasLocal {
			result.CanDrop = append(result.CanDrop, entry.ID)
		}

		return nil
	})
	if err != nil {
		logger.Debug("epoch scan given up", "reason", err)
		return ScanResult{}
	}

	logger.Info("epoch scan complete",
		"totalObjects", total,
		"needFetch", len(result.NeedFetch),
		"canDrop", len(result.CanDrop),
	)

	return result
}
