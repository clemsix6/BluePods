package sync

import (
	"github.com/zeebo/blake3"

	"BluePods/internal/consensus"
	"BluePods/internal/logger"
	"BluePods/internal/state"
	"BluePods/internal/storage"
)

// Fingerprint is the convergence digest of globally replicated state plus the
// locally evaluable supply terms. The CHECKSUM deliberately excludes
// holder-scoped data (standard object content, the attestation signature
// store), the current round, and the per-epoch liveness counters, so it is
// stable across idle rounds and identical on every converged node. What a node
// stores locally is reported beside it, in Objects and CoinsHeld, because no
// checksum shared by holders and non-holders can cover it.
type Fingerprint struct {
	Round        uint64   // Round is the last committed round at the cut (informational, NOT hashed)
	Checksum     [32]byte // Checksum is BLAKE3 over the canonical global state below
	TotalSupply  uint64   // TotalSupply is the protocol supply counter
	CoinsTotal   uint64   // CoinsTotal is the protocol sum-of-coin-balances counter
	TotalBonded  uint64   // TotalBonded is the sum of effective stake over the active set
	Deposits     uint64   // Deposits is the sum of locked storage deposits from the tracker
	FeesInFlight uint64   // FeesInFlight is the epoch's accumulated, undistributed consumed fees

	CoinsHeld uint64         // CoinsHeld is the sum of the balances actually stored in coin objects (NOT hashed)
	Objects   []StoredObject // Objects describes every tracked object whose body is in local storage, sorted by ID (NOT hashed)
}

// ComputeFingerprint captures one consistent cut of the dag and state, and
// digests the globally replicated portion into a single checksum. Two nodes at
// the same committed round with the same fingerprint hold the same replicated
// state. Every term hashed or reported comes from the SAME cut (the dag's
// ExportFingerprintCut, plus domains and singleton objects read from its
// storage snapshot), so nothing here can straddle an epoch or commit boundary.
func ComputeFingerprint(dag *consensus.DAG, st *state.State) Fingerprint {
	cut := dag.ExportFingerprintCut()
	defer cut.DBSnapshot.Close()

	domains := st.ExportDomainsFrom(cut.DBSnapshot)
	singletons, objects := collectTrackedObjects(cut.DBSnapshot, cut.TrackerEntries)

	hasher := blake3.New()
	deposits := hashTrackerEntries(hasher, cut.TrackerEntries)
	hashDomains(hasher, domains)
	totalBonded := hashValidators(hasher, cut.Validators)
	hashEpochChanges(hasher, cut.PendingRemovals, cut.EpochAdditions)
	hashEpochCounters(hasher, cut.CurrentEpoch, cut.IssuanceRateMicro)
	hashSingletons(hasher, singletons)
	hashSupplyTerms(hasher, cut.TotalSupply, cut.CoinsTotal, cut.EpochFees)
	hashCommittedTxs(hasher, cut.DBSnapshot)

	var checksum [32]byte
	hasher.Sum(checksum[:0])

	return Fingerprint{
		Round:        cut.Round,
		Checksum:     checksum,
		TotalSupply:  cut.TotalSupply,
		CoinsTotal:   cut.CoinsTotal,
		TotalBonded:  totalBonded,
		Deposits:     deposits,
		FeesInFlight: cut.EpochFees,
		CoinsHeld:    sumCoinBalances(singletons),
		Objects:      objects,
	}
}

// hashCommittedTxs folds in the transactions the node remembers having processed:
// two nodes that differ here agree today and fork on the next replay.
func hashCommittedTxs(hasher *blake3.Hasher, snap *storage.Snapshot) {
	hashes, err := consensus.CommittedTxs(snap)
	if err != nil {
		logger.Error("fingerprint: read committed transactions", "error", err)
	}

	_, _ = hasher.Write(hashes)
}
