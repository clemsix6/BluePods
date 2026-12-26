package consensus

import (
	"encoding/binary"
	"errors"
	"fmt"

	"BluePods/internal/logger"
	"BluePods/internal/storage"
)

// Epoch-state metadata keys. The epoch counter and the two holder snapshots are
// persisted at every epoch boundary (atomically with the commit cursor) so a
// restarted node serves HoldersForEpoch for its decided epochs without re-running
// transitionEpoch, and never wedges on a cursor that advanced past a boundary.
var (
	currentEpochKey     = metaKey("currentEpoch")     // currentEpochKey holds the persisted epoch counter
	epochHoldersKey     = metaKey("epochHolders")     // epochHoldersKey holds the current epoch's frozen snapshot
	prevEpochHoldersKey = metaKey("prevEpochHolders") // prevEpochHoldersKey holds the grace-window previous snapshot
	strictStartRoundKey = metaKey("strictStartRound") // strictStartRoundKey holds the strict-regime latch; its presence means latched

	producedMembersKey = metaKey("producedMembers")     // producedMembersKey holds the live produced set (members with a committed vertex)
	eligibleHoldersKey = metaKey("eligibleHolders")     // eligibleHoldersKey holds the eligible set frozen with the current snapshot
	prevEligibleKey    = metaKey("prevEligibleHolders") // prevEligibleKey holds the eligible set frozen with the previous snapshot
	nextEligibleKey    = metaKey("nextEligibleHolders") // nextEligibleKey holds the eligible set frozen with the forward proxy

	issuanceRateKey = metaKey("issuanceRate") // issuanceRateKey holds the per-epoch issuance rate the next boundary steps from

	committedMembersKey = metaKey("committedMembers") // committedMembersKey holds the committed member set, persisted with the commit cursor so a restart at any epoch refreezes the same committee instead of a partial one

	liveValidatorsKey = metaKey("liveValidators") // liveValidatorsKey holds the LIVE validator set, persisted with the commit cursor so a restart rebuilds it instead of starting from the bare local identity
)

// errHolderRecord is returned for a frozen committee whose bytes are not exactly what
// encodeHolderSnapshot writes: cut short, or written by a version with another format.
var errHolderRecord = errors.New("frozen committee is truncated or in another version's format")

// blsKeyLen is the byte length of a validator's BLS public key.
const blsKeyLen = 48

// metaKey builds a metadata key by appending name to the shared metadata prefix.
func metaKey(name string) []byte {
	return append(append([]byte{}, prefixMeta...), []byte(name)...)
}

// epochStateKVs returns the persisted epoch/regime state as batch pairs: the epoch
// counter, the issuance rate, the two holder snapshots, the committed member set,
// and the strict latch (only when latched, so an unlatched node writes no latch key
// and restores as unlatched). It is written atomically with the commit cursor both at an epoch
// boundary and, during the genesis epoch, whenever the regime changes (a committed
// registration refreezes the genesis snapshot or fires the latch), so a restart never
// desyncs the cursor from the regime.
func (d *DAG) epochStateKVs() []storage.KeyValue {
	epoch := make([]byte, 8)
	binary.BigEndian.PutUint64(epoch, d.currentEpoch)

	kvs := []storage.KeyValue{
		{Key: currentEpochKey, Value: epoch},
		{Key: issuanceRateKey, Value: binary.BigEndian.AppendUint64(nil, d.issuanceRateMicro)},
		{Key: epochHoldersKey, Value: encodeHolderSnapshot(d.epochHolders)},
		{Key: prevEpochHoldersKey, Value: encodeHolderSnapshot(d.prevEpochHolders)},
		{Key: producedMembersKey, Value: encodeMemberSet(d.producedMembers)},
		{Key: eligibleHoldersKey, Value: encodeMemberSet(d.eligibleHolders)},
		{Key: prevEligibleKey, Value: encodeMemberSet(d.prevEligibleHolders)},
		{Key: nextEligibleKey, Value: encodeMemberSet(d.nextEligibleHolders)},

		// The committed member set is the sole input to the boundary committee freeze.
		// Persisting it here — atomically with the cursor — is what lets a restart at
		// any epoch refreeze the same committee, rather than one filtered through a
		// set rebuilt partially (founder-only, or joiner-only) after boot.
		{Key: committedMembersKey, Value: encodeMemberSet(d.committedMembers)},
	}

	if d.strictLatched {
		start := make([]byte, 8)
		binary.BigEndian.PutUint64(start, d.strictStartRound)
		kvs = append(kvs, storage.KeyValue{Key: strictStartRoundKey, Value: start})
	}

	// The settlement accumulators ride the same atomic batch, so a boundary or dirty
	// write persists the reward-mint inputs together with the holder snapshots.
	return append(kvs, d.accumulatorKVs()...)
}

// restoreEpochState restores the persisted epoch counter and holder snapshots at
// boot, BEFORE the commit loop can call anchorStatus or HoldersForEpoch. A node
// restarted past the first epoch boundary thus serves its decided epochs from the
// restored snapshots instead of wedging (HoldersForEpoch false for a future epoch)
// or silently using the genesis live-set fallback. A fresh node has no persisted
// state, so this is a no-op: currentEpoch stays 0 and the genesis epoch is
// untouched. It is a clean seam the sync importer (Task 0.5b) can reuse to install
// snapshot-carried epoch state on the sync path.
func (d *DAG) restoreEpochState() {
	d.restoreStrictLatch()

	// Restore the settlement accumulators unconditionally: they advance every
	// committed round, including within the genesis epoch that persists no epoch
	// counter, so they must be restored even when currentEpochKey is absent.
	d.restoreAccumulators()

	epoch, ok := d.store.loadMetaUint64(currentEpochKey)
	if !ok {
		return
	}

	d.setCurrentEpoch(epoch)
	d.issuanceRateMicro, _ = d.store.loadMetaUint64(issuanceRateKey)

	if err := d.restoreCommittees(); err != nil {
		d.loadErr = fmt.Errorf("restore the epoch state of the data directory:\n%w", err)
		return
	}

	// Publish the restored quad. This runs at boot before the commit loop or
	// any other goroutine exists (see the function doc), so there is nothing
	// to race; the publish keeps the mirror from staying at its zero value
	// through a restart that resumed past the genesis epoch.
	d.publishEpochMirror()

	// Restore the produced set and the frozen eligible sets beside the snapshots
	// they were frozen with, so designation eligibility survives a restart and the
	// next freeze derives from the same produced history as the rest of the network.
	d.producedMembers = decodeMemberSet(d.store.loadMetaBytes(producedMembersKey))
	d.eligibleHolders = decodeMemberSet(d.store.loadMetaBytes(eligibleHoldersKey))
	d.prevEligibleHolders = decodeMemberSet(d.store.loadMetaBytes(prevEligibleKey))
	d.nextEligibleHolders = decodeMemberSet(d.store.loadMetaBytes(nextEligibleKey))

	// Rebuild the committed member set from the restored genesis snapshot so a node
	// restarted mid-bootstrap keeps refreezing from the full committed committee.
	d.restoreCommittedMembers()

	logger.Info("restored epoch state at boot",
		"epoch", epoch,
		"epochHolders", holderLen(d.epochHolders),
		"strictLatched", d.strictLatched,
		"strictStartRound", d.strictStartRound,
	)
}

// restoreCommittees loads the two frozen committees. One that cannot be read whole is an
// error: a shorter committee would pay an epoch, and count a quorum, on part of the stake.
func (d *DAG) restoreCommittees() (err error) {
	if d.epochHolders, err = decodeHolderSnapshot(d.store.loadMetaBytes(epochHoldersKey)); err != nil {
		return fmt.Errorf("current epoch:\n%w", err)
	}

	if d.prevEpochHolders, err = decodeHolderSnapshot(d.store.loadMetaBytes(prevEpochHoldersKey)); err != nil {
		return fmt.Errorf("previous epoch:\n%w", err)
	}

	d.inferNextCommittee()

	return nil
}

// inferNextCommittee sets the committee the next epoch is weighed against as
// transitionEpoch left it: the current one, or none before the first boundary. It is
// neither stored nor sent, since it would repeat every delegation of the current one.
func (d *DAG) inferNextCommittee() {
	d.nextEpochHolders = nil
	if d.currentEpoch > 0 {
		d.nextEpochHolders = d.epochHolders
	}
}

// restoreStrictLatch restores the strict-regime latch: its persisted key is present
// only when the latch has fired, so a present key means latched at the stored round
// and an absent key leaves the node unlatched (fully relaxed). It runs even when no
// epoch boundary was ever crossed, since the latch fires within the genesis epoch.
func (d *DAG) restoreStrictLatch() {
	start, ok := d.store.loadMetaUint64(strictStartRoundKey)
	if !ok {
		return
	}

	d.strictLatched = true
	d.strictStartRound = start
}

// holderLen returns a snapshot's size, or 0 when it is nil (for logging).
func holderLen(set *ValidatorSet) int {
	if set == nil {
		return 0
	}
	return set.Len()
}

// encodeHolderSnapshot serializes a holder set as exactly what freezeHolders froze: per
// validator its pubkey, BLS key, self-stake, delegated total, jail flag, QUIC address,
// and the positions behind the delegated total. RewardCoin is omitted because a frozen
// holder does not carry it: rewards go to the live validator's coin. A nil set encodes
// as an empty snapshot.
func encodeHolderSnapshot(set *ValidatorSet) []byte {
	if set == nil {
		return binary.BigEndian.AppendUint32(nil, 0)
	}

	all := set.All()
	buf := binary.BigEndian.AppendUint32(nil, uint32(len(all)))
	for _, v := range all {
		buf = appendValidatorRecord(buf, v)
		buf = appendDelegations(buf, v.Delegations)
	}

	return buf
}

// appendValidatorRecord appends one validator's persisted fields to buf.
func appendValidatorRecord(buf []byte, v *ValidatorInfo) []byte {
	buf = append(buf, v.Pubkey[:]...)
	buf = append(buf, v.BLSPubkey[:]...)
	buf = binary.BigEndian.AppendUint64(buf, v.SelfStake)
	buf = binary.BigEndian.AppendUint64(buf, v.DelegatedTotal)
	buf = append(buf, boolByte(v.Jailed))
	buf = binary.BigEndian.AppendUint16(buf, uint16(len(v.QUICAddr)))
	buf = append(buf, v.QUICAddr...)

	return buf
}

// decodeHolderSnapshot rebuilds a holder set from its serialized form via
// AddWithStake, so the restored set carries the same membership and stake weights
// the snapshot was frozen with. Bytes that are not exactly one committee are an error.
//
// No bytes and an empty committee both decode as nil. The codec writes a nil snapshot
// as a count-0 record, and a non-nil empty set would read as "resolved with zero
// holders" in HoldersForEpoch instead of falling through to the frozen genesis set.
func decodeHolderSnapshot(data []byte) (*ValidatorSet, error) {
	if len(data) == 0 {
		return nil, nil
	}

	if len(data) < 4 {
		return nil, errHolderRecord
	}

	set := NewValidatorSet(nil)
	rest := data[4:]

	for range binary.BigEndian.Uint32(data) {
		n, ok := decodeHolder(rest, set)
		if !ok {
			return nil, errHolderRecord
		}
		rest = rest[n:]
	}

	if len(rest) > 0 {
		return nil, errHolderRecord
	}

	if set.Len() == 0 {
		return nil, nil
	}

	return set, nil
}

// decodeHolder decodes one frozen holder, its record then the positions behind it, into
// set. It returns the number of bytes consumed; ok is false when data is too short.
func decodeHolder(data []byte, set *ValidatorSet) (n int, ok bool) {
	pubkey, n, ok := decodeValidatorRecord(data, set)
	if !ok {
		return 0, false
	}

	delegations, m, ok := decodeDelegations(data[n:])
	if !ok {
		return 0, false
	}

	set.SetDelegations(pubkey, delegations)

	return n + m, true
}

// decodeValidatorRecord decodes one validator record from data into set and returns
// its pubkey and the number of bytes consumed. ok is false when data is too short for
// the record.
func decodeValidatorRecord(data []byte, set *ValidatorSet) (pubkey Hash, n int, ok bool) {
	const fixed = 32 + blsKeyLen + 8 + 8 + 1 + 2
	if len(data) < fixed {
		return pubkey, 0, false
	}

	var bls [blsKeyLen]byte
	copy(pubkey[:], data[:32])
	copy(bls[:], data[32:32+blsKeyLen])

	off := 32 + blsKeyLen
	selfStake := binary.BigEndian.Uint64(data[off : off+8])
	delegated := binary.BigEndian.Uint64(data[off+8 : off+16])
	jailed := data[off+16] != 0
	addrLen := int(binary.BigEndian.Uint16(data[off+17 : off+19]))

	off += 19
	if len(data) < off+addrLen {
		return pubkey, 0, false
	}
	quicAddr := string(data[off : off+addrLen])

	set.AddWithStake(pubkey, quicAddr, bls, selfStake, delegated, jailed)
	return pubkey, off + addrLen, true
}

// boolByte encodes a bool as one byte (1 for true, 0 for false).
func boolByte(b bool) byte {
	if b {
		return 1
	}
	return 0
}

// liveValidatorsKV returns the live validator set as a batch pair. It rides every
// commit-cursor advance (see advanceCommitCursor) so a restart over an existing data
// directory rebuilds total_bonded and every validator's stake and reward-coin
// designation as of the last committed round, instead of collapsing to the founder's
// bare genesis self-stake. It is distinct from the frozen epoch holder snapshots: it
// tracks the LIVE set and, unlike them, carries RewardCoin.
func (d *DAG) liveValidatorsKV() storage.KeyValue {
	return storage.KeyValue{Key: liveValidatorsKey, Value: encodeLiveValidators(d.validators)}
}

// encodeLiveValidators serializes a validator set with EVERY field the restart
// rebuild needs. It reuses the shared validator record and appends RewardCoin, the
// one field encodeHolderSnapshot omits (holder snapshots reconstruct through
// AddWithStake, which does not carry it). A nil set encodes as an empty record.
func encodeLiveValidators(set *ValidatorSet) []byte {
	if set == nil {
		return binary.BigEndian.AppendUint32(nil, 0)
	}

	all := set.All()
	buf := binary.BigEndian.AppendUint32(nil, uint32(len(all)))
	for _, v := range all {
		buf = appendValidatorRecord(buf, v)
		buf = append(buf, v.RewardCoin[:]...)
	}

	return buf
}

// LoadLiveValidators decodes the live validator set persisted with the commit cursor,
// or nil when none was persisted (a fresh chain). A restarting node rebuilds its live
// validator set from this — stake, delegated total, jail flag, BLS key, QUIC address,
// and reward coin — the local equivalent of the sync path's buildValidatorSetFromSnapshot.
func LoadLiveValidators(db *storage.Storage) []*ValidatorInfo {
	data, err := db.Get(liveValidatorsKey)
	if err != nil || len(data) == 0 {
		return nil
	}

	return decodeLiveValidators(data)
}

// decodeLiveValidators rebuilds the validator infos serialized by encodeLiveValidators.
// A truncated record stops the decode cleanly.
func decodeLiveValidators(data []byte) []*ValidatorInfo {
	if len(data) < 4 {
		return nil
	}

	count := binary.BigEndian.Uint32(data)
	off := 4
	infos := []*ValidatorInfo{} // grown record by record: a corrupt count must not size it

	for i := uint32(0); i < count; i++ {
		info, n, ok := decodeLiveValidatorRecord(data[off:])
		if !ok {
			break
		}
		infos = append(infos, info)
		off += n
	}

	return infos
}

// decodeLiveValidatorRecord decodes one record written by encodeLiveValidators: the
// shared validator fields followed by the 32-byte reward coin. It returns the info and
// the number of bytes consumed; ok is false when data is too short for the record.
func decodeLiveValidatorRecord(data []byte) (*ValidatorInfo, int, bool) {
	const fixed = 32 + blsKeyLen + 8 + 8 + 1 + 2
	if len(data) < fixed {
		return nil, 0, false
	}

	var info ValidatorInfo
	copy(info.Pubkey[:], data[:32])
	copy(info.BLSPubkey[:], data[32:32+blsKeyLen])

	off := 32 + blsKeyLen
	info.SelfStake = binary.BigEndian.Uint64(data[off : off+8])
	info.DelegatedTotal = binary.BigEndian.Uint64(data[off+8 : off+16])
	info.Jailed = data[off+16] != 0
	addrLen := int(binary.BigEndian.Uint16(data[off+17 : off+19]))

	off += 19
	if len(data) < off+addrLen+32 {
		return nil, 0, false
	}
	info.QUICAddr = string(data[off : off+addrLen])

	off += addrLen
	copy(info.RewardCoin[:], data[off:off+32])

	return &info, off + 32, true
}
