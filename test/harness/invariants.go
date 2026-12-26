package harness

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"BluePods/internal/network"
)

const (
	// convergenceTimeout bounds how long CheckInvariants waits for every
	// alive node to agree on one (round, fingerprint) pair.
	convergenceTimeout = 30 * time.Second

	// convergencePoll is the delay between fingerprint sweeps: rounds keep
	// advancing between polls, and the loop absorbs that skew.
	convergencePoll = 200 * time.Millisecond
)

// CheckInvariants runs the cardinal checks over all alive nodes: schema drift,
// zero rollback, one vertex per round, same verdicts, convergence, held objects,
// supply conservation, frozen validator sets, and liveness. It is registered by
// NewCluster in t.Cleanup (running BEFORE node teardown), and a scenario may call it
// earlier to prove a state it is about to change.
//
// Every check returns an error instead of failing the test itself, so one
// violation never hides another: a cluster that failed to converge still gets
// its supply and its objects checked, against the last sweep collected. The
// diagnostics are dumped once, before the violations, so the verdict is the last
// thing in the log.
func (c *Cluster) CheckInvariants(t *testing.T) {
	t.Helper()

	nodes := c.Nodes()
	violations := []error{
		checkSchemaDrift(nodes),
		checkRollback(nodes),
		checkOneVertexPerRound(nodes, c.liars),
		checkSameVerdicts(nodes),
	}

	fps, err := c.checkConvergence()
	violations = append(violations, err,
		checkObjects(fps),
		checkSupply(fps),
		checkFrozenSets(c.Alive()),
		c.checkLiveness(fps),
	)

	c.report(t, violations)
}

// report fails the test with every non-nil violation, after one diagnostic dump.
func (c *Cluster) report(t *testing.T, violations []error) {
	t.Helper()

	if errors.Join(violations...) == nil {
		return
	}

	c.Dump(t)
	for _, v := range violations {
		if v != nil {
			t.Errorf("%v", v)
		}
	}
}

// checkSchemaDrift reports the first node that ever produced an unparsable JSON
// log line.
func checkSchemaDrift(nodes []*Node) error {
	for _, n := range nodes {
		if n == nil {
			continue
		}

		if err := n.ParseError(); err != nil {
			return fmt.Errorf("node %d: schema drift:\n%w", n.Index, err)
		}
	}

	return nil
}

// checkConvergence polls Client(i).Fingerprint() on every alive node every
// convergencePoll until one sweep observes identical checksums AND identical
// committed rounds across all of them, with every held object consistent, or
// reports a disagreement after convergenceTimeout. Requiring the same round, not
// just the same checksum, matters: a node wedged at an idle tail can otherwise
// present a checksum that trivially matches a converged peer, which is exactly
// the shape of a broken heal. It always returns the last completed sweep (nil if
// every sweep errored), agreeing or not, for the checks that run after it.
func (c *Cluster) checkConvergence() (map[int]network.FingerprintResponse, error) {
	ctx, cancel := context.WithTimeout(context.Background(), convergenceTimeout)
	defer cancel()

	return pollConvergence(ctx, convergenceTimeout, convergencePoll, c.sweepFingerprints)
}

// pollConvergence repeatedly calls sweep every poll until it reports
// agreement or ctx ends, returning the last completed sweep (nil if every
// sweep errored) either way. timeout is only for the error message (ctx has
// already expired by the time it is formatted, so its own deadline cannot be
// read back). Factored out of checkConvergence as a pure function of its
// inputs so it can be driven by a fake sweep and a short ctx/timeout in
// tests, without waiting on the real convergenceTimeout.
func pollConvergence(
	ctx context.Context,
	timeout, poll time.Duration,
	sweep func() (map[int]network.FingerprintResponse, bool, error),
) (map[int]network.FingerprintResponse, error) {
	ticker := time.NewTicker(poll)
	defer ticker.Stop()

	var lastFPs map[int]network.FingerprintResponse
	var lastErr error

	for {
		fps, agree, err := sweep()
		if err != nil {
			lastErr = err
		} else {
			lastFPs = fps
			if agree {
				return fps, nil
			}
		}

		select {
		case <-ticker.C:
			continue
		case <-ctx.Done():
			return lastFPs, fmt.Errorf("convergence: nodes did not agree on (round, fingerprint, held objects) within %v (last error=%v, sweep=%s)",
				timeout, lastErr, describeFingerprints(lastFPs))
		}
	}
}

// sweepFingerprints fetches one fingerprint from every alive node. It
// returns agree=true when every node reports the same round and checksum and no
// held object contradicts another holder or its own tracker. Objects are part of
// the agreement, not only checked after it, because a holder that just inherited
// an object at an epoch boundary may still be fetching it. An empty alive set
// trivially agrees (nothing to converge).
func (c *Cluster) sweepFingerprints() (map[int]network.FingerprintResponse, bool, error) {
	alive := c.Alive()

	fps := make(map[int]network.FingerprintResponse, len(alive))

	for _, n := range alive {
		cli, err := c.newClientFor(n)
		if err != nil {
			return nil, false, fmt.Errorf("node %d: connect:\n%w", n.Index, err)
		}

		fp, err := cli.Fingerprint()
		if err != nil {
			return nil, false, fmt.Errorf("node %d: fingerprint:\n%w", n.Index, err)
		}
		if fp.Err != "" {
			return nil, false, fmt.Errorf("node %d: fingerprint refused: %s", n.Index, fp.Err)
		}

		fps[n.Index] = *fp
	}

	return fps, fingerprintsAgree(fps) && checkObjects(fps) == nil, nil
}

// fingerprintsAgree reports whether every fingerprint in fps shares the same
// round and checksum.
func fingerprintsAgree(fps map[int]network.FingerprintResponse) bool {
	first := true

	var round uint64
	var checksum [32]byte

	for _, fp := range fps {
		if first {
			round, checksum = fp.Round, fp.Checksum
			first = false
			continue
		}
		if fp.Round != round || fp.Checksum != checksum {
			return false
		}
	}

	return true
}

// describeFingerprints renders a sweep for failure diagnostics.
func describeFingerprints(fps map[int]network.FingerprintResponse) string {
	if len(fps) == 0 {
		return "<none>"
	}

	var b strings.Builder
	for i, fp := range fps {
		fmt.Fprintf(&b, "[node %d round=%d checksum=%s] ", i, fp.Round, hex.EncodeToString(fp.Checksum[:4]))
	}

	return b.String()
}

// checkSupply verifies, on every fingerprint in fps, that coinsTotal +
// totalBonded + deposits + feesInFlight == totalSupply, and that the coins_total
// counter equals the balances really stored in coin objects. The identity alone
// only compares counters with each other: money created or lost inside an object
// would leave it balanced. It is a pure function so it can be unit tested against
// a fabricated sweep.
func checkSupply(fps map[int]network.FingerprintResponse) error {
	for i, fp := range fps {
		sum := fp.CoinsTotal + fp.TotalBonded + fp.Deposits + fp.FeesInFlight
		if sum != fp.TotalSupply {
			return fmt.Errorf(
				"supply: node %d: coinsTotal(%d)+totalBonded(%d)+deposits(%d)+feesInFlight(%d)=%d != totalSupply(%d)",
				i, fp.CoinsTotal, fp.TotalBonded, fp.Deposits, fp.FeesInFlight, sum, fp.TotalSupply)
		}

		if fp.CoinsHeld != fp.CoinsTotal {
			return fmt.Errorf("supply: node %d: its coin objects hold %d, its coins_total counter says %d",
				i, fp.CoinsHeld, fp.CoinsTotal)
		}
	}

	return nil
}
