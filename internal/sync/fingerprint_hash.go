package sync

import (
	"bytes"
	"encoding/binary"
	"sort"

	"github.com/zeebo/blake3"

	"BluePods/internal/consensus"
	"BluePods/internal/logger"
	"BluePods/internal/state"
	"BluePods/internal/storage"
)

// hashCommittedTxs folds in the transactions the node remembers having processed:
// two nodes that differ here agree today and fork on the next replay.
func hashCommittedTxs(hasher *blake3.Hasher, snap *storage.Snapshot) {
	hashes, err := consensus.CommittedTxs(snap)
	if err != nil {
		logger.Error("fingerprint: read committed transactions", "error", err)
	}

	_, _ = hasher.Write(hashes)
}

// hashTrackerEntries writes the tracker entries sorted by object ID (id,
// version, replication, fees, parent kind, parent, child count) and returns
// the sum of their fees: the running total of locked storage deposits. The
// parent kind, parent reference, and child count are hashed so a divergence
// in the object parent hierarchy — not just in version, replication, or fees
// — surfaces in the convergence fingerprint.
func hashTrackerEntries(h *blake3.Hasher, entries []consensus.ObjectTrackerEntry) uint64 {
	sorted := make([]consensus.ObjectTrackerEntry, len(entries))
	copy(sorted, entries)
	sort.Slice(sorted, func(i, j int) bool { return bytes.Compare(sorted[i].ID[:], sorted[j].ID[:]) < 0 })

	var buf [8]byte
	binary.BigEndian.PutUint32(buf[:4], uint32(len(sorted)))
	h.Write(buf[:4])

	var deposits uint64

	for _, e := range sorted {
		h.Write(e.ID[:])
		binary.BigEndian.PutUint64(buf[:], e.Version)
		h.Write(buf[:])
		binary.BigEndian.PutUint16(buf[:2], e.Replication)
		h.Write(buf[:2])
		binary.BigEndian.PutUint64(buf[:], e.Fees)
		h.Write(buf[:])
		h.Write([]byte{e.ParentKind})
		h.Write(e.Parent[:])
		binary.BigEndian.PutUint32(buf[:4], e.ChildCount)
		h.Write(buf[:4])
		deposits += e.Fees
	}

	return deposits
}

// hashDomains writes the domain entries sorted by name (name, object,
// owner, expiry epoch), so a divergence in either the lease's owner or its
// expiry — not just the object it resolves to — surfaces in the convergence
// fingerprint.
func hashDomains(h *blake3.Hasher, entries []state.DomainEntry) {
	sorted := make([]state.DomainEntry, len(entries))
	copy(sorted, entries)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	var buf [8]byte
	binary.BigEndian.PutUint32(buf[:4], uint32(len(sorted)))
	h.Write(buf[:4])

	for _, e := range sorted {
		nameBytes := []byte(e.Name)
		binary.BigEndian.PutUint32(buf[:4], uint32(len(nameBytes)))
		h.Write(buf[:4])
		h.Write(nameBytes)
		h.Write(e.ObjectID[:])
		h.Write(e.Owner[:])
		binary.BigEndian.PutUint64(buf[:], e.ExpiryEpoch)
		h.Write(buf[:])
	}
}

// hashValidators writes the validators sorted by pubkey (pubkey, selfStake,
// delegatedTotal, jailed, rewardCoin) and returns the unconditional sum of self
// plus delegated stake — jailed validators are included, since jailed stake has not
// returned to coins (unlike EffectiveStake, a consensus weight that zeroes a
// jailed validator's vote). RewardCoin is hashed because it steers where each
// epoch's liquid reward is credited: two nodes that designate different reward
// coins for the same validator will credit different coins at the boundary, so the
// designation must be part of the convergence digest for that split to surface here
// rather than silently, as diverging coin bytes an epoch later.
func hashValidators(h *blake3.Hasher, validators []*consensus.ValidatorInfo) uint64 {
	sorted := make([]*consensus.ValidatorInfo, len(validators))
	copy(sorted, validators)
	sort.Slice(sorted, func(i, j int) bool { return bytes.Compare(sorted[i].Pubkey[:], sorted[j].Pubkey[:]) < 0 })

	var buf [8]byte
	binary.BigEndian.PutUint32(buf[:4], uint32(len(sorted)))
	h.Write(buf[:4])

	var totalBonded uint64

	for _, v := range sorted {
		h.Write(v.Pubkey[:])
		binary.BigEndian.PutUint64(buf[:], v.SelfStake)
		h.Write(buf[:])
		binary.BigEndian.PutUint64(buf[:], v.DelegatedTotal)
		h.Write(buf[:])

		var jailedByte [1]byte
		if v.Jailed {
			jailedByte[0] = 1
		}
		h.Write(jailedByte[:])

		h.Write(v.RewardCoin[:])

		totalBonded += v.SelfStake + v.DelegatedTotal
	}

	return totalBonded
}

// hashEpochChanges writes the sorted pending validator removals and the
// sorted validators added this epoch.
func hashEpochChanges(h *blake3.Hasher, pendingRemovals, epochAdditions []consensus.Hash) {
	var buf [4]byte

	binary.BigEndian.PutUint32(buf[:], uint32(len(pendingRemovals)))
	h.Write(buf[:])
	for _, pk := range pendingRemovals {
		h.Write(pk[:])
	}

	binary.BigEndian.PutUint32(buf[:], uint32(len(epochAdditions)))
	h.Write(buf[:])
	for _, pk := range epochAdditions {
		h.Write(pk[:])
	}
}

// hashEpochCounters writes the current epoch number and the thermostat's
// per-epoch issuance rate.
func hashEpochCounters(h *blake3.Hasher, currentEpoch, issuanceRateMicro uint64) {
	var buf [8]byte

	binary.BigEndian.PutUint64(buf[:], currentEpoch)
	h.Write(buf[:])

	binary.BigEndian.PutUint64(buf[:], issuanceRateMicro)
	h.Write(buf[:])
}

// hashSingletons writes the full serialized bytes of every singleton object,
// already sorted by ID.
func hashSingletons(h *blake3.Hasher, singletons []singletonEntry) {
	var buf [4]byte

	binary.BigEndian.PutUint32(buf[:], uint32(len(singletons)))
	h.Write(buf[:])

	for _, s := range singletons {
		h.Write(s.id[:])
		binary.BigEndian.PutUint32(buf[:], uint32(len(s.data)))
		h.Write(buf[:])
		h.Write(s.data)
	}
}

// hashSupplyTerms writes the protocol supply counters as big-endian u64s.
func hashSupplyTerms(h *blake3.Hasher, totalSupply, coinsTotal, feesInFlight uint64) {
	var buf [8]byte

	binary.BigEndian.PutUint64(buf[:], totalSupply)
	h.Write(buf[:])

	binary.BigEndian.PutUint64(buf[:], coinsTotal)
	h.Write(buf[:])

	binary.BigEndian.PutUint64(buf[:], feesInFlight)
	h.Write(buf[:])
}
