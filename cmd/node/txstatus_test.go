package main

import (
	"testing"

	"BluePods/internal/consensus"
	"BluePods/internal/network"
)

func TestTxStatusIndexLifecycle(t *testing.T) {
	x := newTxStatusIndex()
	var h [32]byte
	h[0] = 0xAA

	if st, _ := x.get(h); st != network.TxStateUnknown {
		t.Fatalf("unseen hash state = %d, want unknown", st)
	}

	x.markPending(h, 100)
	if st, _ := x.get(h); st != network.TxStatePending {
		t.Fatalf("state = %d, want pending", st)
	}

	x.markCommitted(consensus.CommittedTx{Hash: h, Round: 102, Success: false, Reason: consensus.FailVersion})
	st, reason := x.get(h)
	if st != network.TxStateFailed || reason != uint8(consensus.FailVersion) {
		t.Fatalf("state=%d reason=%d, want failed/version", st, reason)
	}

	x.prune(100 + txStatusRetentionRounds + 1)
	if st, _ := x.get(h); st != network.TxStateUnknown {
		t.Fatalf("state after prune = %d, want unknown", st)
	}
}

// TestTxStatus_FinalizedStays reports a transaction finalized, then the refusals the
// same hash can meet afterwards: sent again past its last epoch, or copied with a damaged
// signature. A wallet told that a payment failed would make it twice. Before it is
// finalized, a refused copy must not hide the genuine one's success.
func TestTxStatus_FinalizedStays(t *testing.T) {
	x := newTxStatusIndex()
	hash := [32]byte{0xBB}

	x.markCommitted(consensus.CommittedTx{Hash: hash, Reason: consensus.FailAuth, Round: 99})
	if state, _ := x.get(hash); state != network.TxStateFailed {
		t.Fatalf("state = %d after a refused copy, want failed", state)
	}

	x.markCommitted(consensus.CommittedTx{Hash: hash, Success: true, Round: 100})
	for _, refusal := range []consensus.FailReason{consensus.FailNone, consensus.FailExpired, consensus.FailAuth} {
		if refusal != consensus.FailNone {
			x.markCommitted(consensus.CommittedTx{Hash: hash, Reason: refusal, Round: 200})
		}
		x.markPending(hash, 201)

		if state, reason := x.get(hash); state != network.TxStateFinalized || reason != 0 {
			t.Errorf("after %v: state %d, reason %d, want finalized", refusal, state, reason)
		}
	}
}

// TestTxStatus_SentAgainAfterBeingTooEarly sends a transaction whose last epoch is too far
// ahead, then the same bytes once it is within reach. Meanwhile it is pending, not refused:
// a wallet told that a payment failed would make it twice. Other refusals stand.
func TestTxStatus_SentAgainAfterBeingTooEarly(t *testing.T) {
	for reason, want := range map[consensus.FailReason]uint8{
		consensus.FailTooFar:  network.TxStatePending,
		consensus.FailExpired: network.TxStateFailed,
		consensus.FailVersion: network.TxStateFailed,
	} {
		x := newTxStatusIndex()
		hash := [32]byte{0xCC}

		x.markPending(hash, 100)
		x.markCommitted(consensus.CommittedTx{Hash: hash, Reason: reason, Round: 102})
		if state, _ := x.get(hash); state != network.TxStateFailed {
			t.Fatalf("%v: state = %d once refused, want failed", reason, state)
		}

		x.markPending(hash, 1100)
		if state, _ := x.get(hash); state != want {
			t.Errorf("%v: state = %d once sent again, want %d", reason, state, want)
		}
	}
}
