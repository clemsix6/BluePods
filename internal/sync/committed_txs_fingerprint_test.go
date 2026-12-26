package sync

import (
	"testing"

	"BluePods/internal/consensus"
)

// TestComputeFingerprint_CommittedTxsHashed records one more processed transaction on a
// node and expects its fingerprint to move. Two nodes that do not remember the same
// transactions hold the same objects today and fork on the next replay, so the
// fingerprint is the only place the difference shows in time.
func TestComputeFingerprint_CommittedTxsHashed(t *testing.T) {
	dag, st, db := newFingerprintTestTrio(t)

	seen := map[[32]byte]string{ComputeFingerprint(dag, st).Checksum: "no transaction"}

	for _, tx := range []struct {
		name string         // name describes the state reached
		hash consensus.Hash // hash is the transaction recorded to reach it
	}{
		{"one transaction", consensus.Hash{0x01}},
		{"a second one", consensus.Hash{0x01, 31: 0x01}},
	} {
		records, err := consensus.CommittedTxRecords(append(make([]byte, 8), tx.hash[:]...))
		if err != nil {
			t.Fatalf("build the record: %v", err)
		}
		if err := db.SetBatch(records); err != nil {
			t.Fatalf("record transaction: %v", err)
		}

		checksum := ComputeFingerprint(dag, st).Checksum
		if same, known := seen[checksum]; known {
			t.Errorf("the fingerprint is the same with %s and with %s", tx.name, same)
		}
		seen[checksum] = tx.name
	}
}
