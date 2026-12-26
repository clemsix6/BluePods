package sync

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sort"

	flatbuffers "github.com/google/flatbuffers/go"
	"github.com/klauspost/compress/zstd"
	"github.com/zeebo/blake3"

	"BluePods/internal/consensus"
	"BluePods/internal/state"
	"BluePods/internal/storage"
	"BluePods/internal/types"
	"BluePods/internal/validation"
)

const (
	// snapshotVersion is the current snapshot format version. Bumped to 16 with
	// the domain leaf's owner and expiry: SnapshotDomain now carries them, and
	// a snapshot built before they existed cannot answer the epoch sweep or
	// the fingerprint correctly, so it is rejected outright rather than decoded
	// as a leaf with a zero owner and no expiry.
	snapshotVersion = 16

	// objectKeySize is the size of object keys (32 bytes for ID).
	objectKeySize = 32

	// blsSignatureSize is the size of a stored BLS signature in bytes.
	blsSignatureSize = 96

	// maxSnapshotSize is the largest snapshot a node will decompress. It bounds the
	// memory a source can make a joining node reserve, far above any real state that
	// fits in one snapshot message.
	maxSnapshotSize = 1 << 30
)

// prefixObjectSig is the storage prefix for eager per-object signatures.
// It mirrors aggregation's sigstore key layout ("objsig:" || id[32]); kept
// local so sync does not import the aggregation package.
var prefixObjectSig = []byte("objsig:")

// Storage key prefixes used by consensus (must be skipped when iterating objects).
var (
	prefixVertex  = []byte("v:")
	prefixRound   = []byte("r:")
	prefixMeta    = []byte("m:")
	prefixTracker = []byte("t:")
	prefixDomain  = []byte("d:")
)

// keyIterator is the read surface CreateSnapshot needs to collect object and
// signature state: whole-store and prefix iteration. Both *storage.Storage and
// *storage.Snapshot satisfy it, so the snapshot manager can pass a consistent cut
// (a storage snapshot taken inside the commit hold) instead of the live store.
type keyIterator interface {
	// Iterate visits every key-value pair in lexicographic key order.
	Iterate(fn func(key, value []byte) error) error

	// IteratePrefix visits every key-value pair with the given prefix.
	IteratePrefix(prefix []byte, fn func(key, value []byte) error) error
}

// CreateSnapshot creates a snapshot of the current committed state.
// It iterates over all objects in src, excluding consensus data. src is a
// consistent read view (a storage snapshot taken inside the commit cut), so the
// objects and signatures pair with the same committed frontier as the cursor and
// vertices. totalSupply and coinsTotal are the protocol supply counters and
// issuanceRateMicro the thermostat's per-epoch rate; all are persisted and
// checksum-covered.
func CreateSnapshot(src keyIterator, lastCommittedRound uint64, validators []*consensus.ValidatorInfo, vertices []consensus.VertexEntry, trackerEntries []consensus.ObjectTrackerEntry, domainEntries []state.DomainEntry, totalSupply, coinsTotal, issuanceRateMicro uint64, epochState []byte) ([]byte, error) {
	objects, err := collectObjects(src)
	if err != nil {
		return nil, fmt.Errorf("collect objects:\n%w", err)
	}

	signatures, err := collectSignatures(src)
	if err != nil {
		return nil, fmt.Errorf("collect signatures:\n%w", err)
	}

	data := buildSnapshot(lastCommittedRound, objects, validators, vertices, trackerEntries, domainEntries, signatures, totalSupply, coinsTotal, issuanceRateMicro, epochState)

	return data, nil
}

// collectObjects iterates src and returns all objects (excluding consensus data).
func collectObjects(src keyIterator) ([]objectEntry, error) {
	var objects []objectEntry

	err := src.Iterate(func(key, value []byte) error {
		if isConsensusKey(key) {
			return nil
		}

		// Object keys are exactly 32 bytes
		if len(key) != objectKeySize {
			return nil
		}

		// Copy key and value to avoid iterator invalidation
		keyCopy := make([]byte, len(key))
		copy(keyCopy, key)

		valueCopy := make([]byte, len(value))
		copy(valueCopy, value)

		objects = append(objects, objectEntry{
			id:   keyCopy,
			data: valueCopy,
		})

		return nil
	})

	if err != nil {
		return nil, err
	}

	return objects, nil
}

// objectEntry holds an object's ID and serialized data.
type objectEntry struct {
	id   []byte
	data []byte
}

// sigEntry holds an eager per-object signature for snapshot transport.
type sigEntry struct {
	id      [32]byte // id is the object identifier
	version uint64   // version is the attested object version
	sig     []byte   // sig is the 96-byte BLS signature
}

// collectSignatures scans the objsig: prefix and returns the stored signatures.
// Stored values are version_u64_BE(8) || sig(96); malformed entries are skipped.
func collectSignatures(src keyIterator) ([]sigEntry, error) {
	var sigs []sigEntry

	err := src.IteratePrefix(prefixObjectSig, func(key, value []byte) error {
		if len(key) != len(prefixObjectSig)+32 || len(value) != 8+blsSignatureSize {
			return nil
		}

		var e sigEntry
		copy(e.id[:], key[len(prefixObjectSig):])
		e.version = binary.BigEndian.Uint64(value[:8])

		e.sig = make([]byte, blsSignatureSize)
		copy(e.sig, value[8:])

		sigs = append(sigs, e)

		return nil
	})

	if err != nil {
		return nil, err
	}

	return sigs, nil
}

// sortSignatures sorts signatures by object ID for deterministic ordering.
func sortSignatures(sigs []sigEntry) {
	sort.Slice(sigs, func(i, j int) bool {
		return bytes.Compare(sigs[i].id[:], sigs[j].id[:]) < 0
	})
}

// isConsensusKey returns true if the key belongs to consensus data.
func isConsensusKey(key []byte) bool {
	return bytes.HasPrefix(key, prefixVertex) ||
		bytes.HasPrefix(key, prefixRound) ||
		bytes.HasPrefix(key, prefixMeta) ||
		bytes.HasPrefix(key, prefixTracker) ||
		bytes.HasPrefix(key, prefixDomain)
}

// buildSnapshot creates the FlatBuffers snapshot with checksum.
func buildSnapshot(lastCommittedRound uint64, objects []objectEntry, validators []*consensus.ValidatorInfo, vertices []consensus.VertexEntry, trackerEntries []consensus.ObjectTrackerEntry, domainEntries []state.DomainEntry, signatures []sigEntry, totalSupply, coinsTotal, issuanceRateMicro uint64, epochState []byte) []byte {
	// Sort objects by ID for deterministic checksum
	sortObjects(objects)

	// Sort validators for deterministic checksum
	sortValidatorInfos(validators)

	// Sort signatures by ID for deterministic checksum
	sortSignatures(signatures)

	// Compute checksum over canonical data (includes tracker entries and domain entries)
	checksum := computeChecksumWithInfo(snapshotVersion, lastCommittedRound, objects, validators, trackerEntries, domainEntries, signatures, totalSupply, coinsTotal, issuanceRateMicro, epochState)

	// Build FlatBuffers
	builder := flatbuffers.NewBuilder(1024)

	// Build objects vector
	objectOffsets := make([]flatbuffers.UOffsetT, len(objects))
	for i, obj := range objects {
		idOffset := builder.CreateByteVector(obj.id)
		dataOffset := builder.CreateByteVector(obj.data)

		types.SnapshotObjectStart(builder)
		types.SnapshotObjectAddId(builder, idOffset)
		types.SnapshotObjectAddData(builder, dataOffset)
		objectOffsets[i] = types.SnapshotObjectEnd(builder)
	}

	types.SnapshotStartObjectsVector(builder, len(objectOffsets))
	for i := len(objectOffsets) - 1; i >= 0; i-- {
		builder.PrependUOffsetT(objectOffsets[i])
	}
	objectsVector := builder.EndVector(len(objectOffsets))

	// Build validators vector (encoded with addresses)
	validatorsData := encodeValidators(validators)
	validatorsOffset := builder.CreateByteVector(validatorsData)

	checksumOffset := builder.CreateByteVector(checksum[:])

	// Build vertices vector
	vertexOffsets := make([]flatbuffers.UOffsetT, len(vertices))
	for i, v := range vertices {
		dataOffset := builder.CreateByteVector(v.Data)

		types.SnapshotVertexStart(builder)
		types.SnapshotVertexAddRound(builder, v.Round)
		types.SnapshotVertexAddData(builder, dataOffset)
		types.SnapshotVertexAddCommitted(builder, v.Committed)
		vertexOffsets[i] = types.SnapshotVertexEnd(builder)
	}

	types.SnapshotStartVerticesVector(builder, len(vertexOffsets))
	for i := len(vertexOffsets) - 1; i >= 0; i-- {
		builder.PrependUOffsetT(vertexOffsets[i])
	}
	verticesVector := builder.EndVector(len(vertexOffsets))

	// Build object versions vector (with replication, fees, and parent/child-count)
	versionOffsets := make([]flatbuffers.UOffsetT, len(trackerEntries))
	for i, entry := range trackerEntries {
		idOffset := builder.CreateByteVector(entry.ID[:])
		parentOffset := builder.CreateByteVector(entry.Parent[:])

		types.ObjectVersionStart(builder)
		types.ObjectVersionAddId(builder, idOffset)
		types.ObjectVersionAddVersion(builder, entry.Version)
		types.ObjectVersionAddReplication(builder, entry.Replication)
		types.ObjectVersionAddFees(builder, entry.Fees)
		types.ObjectVersionAddParentKind(builder, entry.ParentKind)
		types.ObjectVersionAddParent(builder, parentOffset)
		types.ObjectVersionAddChildCount(builder, entry.ChildCount)
		versionOffsets[i] = types.ObjectVersionEnd(builder)
	}

	types.SnapshotStartObjectVersionsVector(builder, len(versionOffsets))
	for i := len(versionOffsets) - 1; i >= 0; i-- {
		builder.PrependUOffsetT(versionOffsets[i])
	}
	versionsVector := builder.EndVector(len(versionOffsets))

	// Sort domain entries for deterministic ordering
	sortDomainEntries(domainEntries)

	// Build domains vector
	domainOffsets := make([]flatbuffers.UOffsetT, len(domainEntries))
	for i, entry := range domainEntries {
		nameOffset := builder.CreateString(entry.Name)
		objIdOffset := builder.CreateByteVector(entry.ObjectID[:])
		ownerOffset := builder.CreateByteVector(entry.Owner[:])

		types.SnapshotDomainStart(builder)
		types.SnapshotDomainAddName(builder, nameOffset)
		types.SnapshotDomainAddObjectId(builder, objIdOffset)
		types.SnapshotDomainAddOwner(builder, ownerOffset)
		types.SnapshotDomainAddExpiryEpoch(builder, entry.ExpiryEpoch)
		domainOffsets[i] = types.SnapshotDomainEnd(builder)
	}

	types.SnapshotStartDomainsVector(builder, len(domainOffsets))
	for i := len(domainOffsets) - 1; i >= 0; i-- {
		builder.PrependUOffsetT(domainOffsets[i])
	}
	domainsVector := builder.EndVector(len(domainOffsets))

	// Build signatures vector (sorted above for determinism)
	sigOffsets := make([]flatbuffers.UOffsetT, len(signatures))
	for i, s := range signatures {
		idOffset := builder.CreateByteVector(s.id[:])
		sigOffset := builder.CreateByteVector(s.sig)

		types.ObjectSigStart(builder)
		types.ObjectSigAddId(builder, idOffset)
		types.ObjectSigAddVersion(builder, s.version)
		types.ObjectSigAddSig(builder, sigOffset)
		sigOffsets[i] = types.ObjectSigEnd(builder)
	}

	types.SnapshotStartSignaturesVector(builder, len(sigOffsets))
	for i := len(sigOffsets) - 1; i >= 0; i-- {
		builder.PrependUOffsetT(sigOffsets[i])
	}
	signaturesVector := builder.EndVector(len(sigOffsets))

	// Opaque consensus regime state (encoded by the consensus package).
	epochStateOffset := builder.CreateByteVector(epochState)

	types.SnapshotStart(builder)
	types.SnapshotAddVersion(builder, snapshotVersion)
	types.SnapshotAddLastCommittedRound(builder, lastCommittedRound)
	types.SnapshotAddObjects(builder, objectsVector)
	types.SnapshotAddValidators(builder, validatorsOffset)
	types.SnapshotAddChecksum(builder, checksumOffset)
	types.SnapshotAddVertices(builder, verticesVector)
	types.SnapshotAddObjectVersions(builder, versionsVector)
	types.SnapshotAddDomains(builder, domainsVector)
	types.SnapshotAddSignatures(builder, signaturesVector)
	types.SnapshotAddTotalSupply(builder, totalSupply)
	types.SnapshotAddCoinsTotal(builder, coinsTotal)
	types.SnapshotAddIssuanceRateMicro(builder, issuanceRateMicro)
	types.SnapshotAddEpochState(builder, epochStateOffset)
	offset := types.SnapshotEnd(builder)
	builder.Finish(offset)

	return builder.FinishedBytes()
}

// sortValidatorInfos sorts validators by pubkey for deterministic ordering.
func sortValidatorInfos(validators []*consensus.ValidatorInfo) {
	sort.Slice(validators, func(i, j int) bool {
		return bytes.Compare(validators[i].Pubkey[:], validators[j].Pubkey[:]) < 0
	})
}

// validatorStakeBytes is the size of the stake suffix appended to each validator
// record: 8-byte self-stake + 8-byte delegated total + 1-byte jail flag.
const validatorStakeBytes = 17

// validatorRewardCoinBytes is the size of the reward-coin suffix appended after
// the stake suffix: a fixed 32-byte coin ID (zero when the validator designates
// none).
const validatorRewardCoinBytes = 32

// encodeValidators encodes validators with their QUIC address, BLS pubkey, stake,
// and reward coin.
// Format per validator: 32-byte pubkey + u16 quic_len + quic_bytes + 48-byte
// bls_pubkey + 8-byte self_stake (BE) + 8-byte delegated_total (BE) + 1-byte
// jailed + 32-byte reward_coin.
func encodeValidators(validators []*consensus.ValidatorInfo) []byte {
	var buf bytes.Buffer

	for _, v := range validators {
		// Pubkey (32 bytes)
		buf.Write(v.Pubkey[:])

		// QUIC address (u16 len + bytes)
		quicBytes := []byte(v.QUICAddr)
		lenBuf := make([]byte, 2)
		binary.LittleEndian.PutUint16(lenBuf, uint16(len(quicBytes)))
		buf.Write(lenBuf)
		buf.Write(quicBytes)

		// BLS pubkey (48 bytes fixed)
		buf.Write(v.BLSPubkey[:])

		// Stake suffix: self-stake, delegated total (8 BE each), jailed (1 byte)
		stakeBuf := make([]byte, validatorStakeBytes)
		binary.BigEndian.PutUint64(stakeBuf[0:8], v.SelfStake)
		binary.BigEndian.PutUint64(stakeBuf[8:16], v.DelegatedTotal)
		if v.Jailed {
			stakeBuf[16] = 1
		}
		buf.Write(stakeBuf)

		// Reward coin (32 bytes fixed; zero when unset)
		buf.Write(v.RewardCoin[:])
	}

	return buf.Bytes()
}

// decodeValidators decodes validators from snapshot format.
func decodeValidators(data []byte) []*consensus.ValidatorInfo {
	var validators []*consensus.ValidatorInfo

	for len(data) >= 32 {
		v := &consensus.ValidatorInfo{}

		// Pubkey (32 bytes)
		copy(v.Pubkey[:], data[:32])
		data = data[32:]

		// QUIC address
		if len(data) < 2 {
			break
		}
		quicLen := binary.LittleEndian.Uint16(data[:2])
		data = data[2:]
		if len(data) < int(quicLen) {
			break
		}
		v.QUICAddr = string(data[:quicLen])
		data = data[quicLen:]

		// BLS pubkey (48 bytes fixed)
		if len(data) < 48 {
			break
		}
		copy(v.BLSPubkey[:], data[:48])
		data = data[48:]

		// Stake suffix (17 bytes). Guard before reading so the trailing stake
		// bytes of the last validator are never misread as the next record's
		// pubkey, which would yield a phantom validator.
		if len(data) < validatorStakeBytes {
			break
		}
		v.SelfStake = binary.BigEndian.Uint64(data[0:8])
		v.DelegatedTotal = binary.BigEndian.Uint64(data[8:16])
		v.Jailed = data[16] != 0
		data = data[validatorStakeBytes:]

		// Reward coin (32 bytes). Guard before reading so the trailing reward-coin
		// bytes of the last validator are never misread as the next record's
		// pubkey, which would yield a phantom validator.
		if len(data) < validatorRewardCoinBytes {
			break
		}
		copy(v.RewardCoin[:], data[:validatorRewardCoinBytes])
		data = data[validatorRewardCoinBytes:]

		validators = append(validators, v)
	}

	return validators
}

// sortObjects sorts objects by ID for deterministic ordering.
func sortObjects(objects []objectEntry) {
	sort.Slice(objects, func(i, j int) bool {
		return bytes.Compare(objects[i].id, objects[j].id) < 0
	})
}

// computeChecksumWithInfo computes a blake3 checksum over canonical snapshot data.
// Format: version (4 bytes) + round (8 bytes) + encoded validators + objects + tracker entries + domain entries + signatures + total_supply (8 bytes) + coins_total (8 bytes) + issuance_rate_micro (8 bytes)
func computeChecksumWithInfo(version uint32, round uint64, objects []objectEntry, validators []*consensus.ValidatorInfo, trackerEntries []consensus.ObjectTrackerEntry, domainEntries []state.DomainEntry, signatures []sigEntry, totalSupply, coinsTotal, issuanceRateMicro uint64, epochState []byte) [32]byte {
	hasher := blake3.New()

	// Write version
	var buf [8]byte
	binary.BigEndian.PutUint32(buf[:4], version)
	hasher.Write(buf[:4])

	// Write round
	binary.BigEndian.PutUint64(buf[:], round)
	hasher.Write(buf[:])

	// Write encoded validators (already sorted)
	validatorsData := encodeValidators(validators)
	binary.BigEndian.PutUint32(buf[:4], uint32(len(validatorsData)))
	hasher.Write(buf[:4])
	hasher.Write(validatorsData)

	// Write each object (already sorted)
	for _, obj := range objects {
		hasher.Write(obj.id)
		binary.BigEndian.PutUint32(buf[:4], uint32(len(obj.data)))
		hasher.Write(buf[:4])
		hasher.Write(obj.data)
	}

	// Write tracker entries (sorted by ID for determinism)
	sortTrackerEntries(trackerEntries)
	binary.BigEndian.PutUint32(buf[:4], uint32(len(trackerEntries)))
	hasher.Write(buf[:4])

	for _, entry := range trackerEntries {
		hasher.Write(entry.ID[:])
		binary.BigEndian.PutUint64(buf[:], entry.Version)
		hasher.Write(buf[:])
		binary.BigEndian.PutUint16(buf[:2], entry.Replication)
		hasher.Write(buf[:2])
		binary.BigEndian.PutUint64(buf[:], entry.Fees)
		hasher.Write(buf[:])
		hasher.Write([]byte{entry.ParentKind})
		hasher.Write(entry.Parent[:])
		binary.BigEndian.PutUint32(buf[:4], entry.ChildCount)
		hasher.Write(buf[:4])
	}

	// Write domain entries (already sorted)
	binary.BigEndian.PutUint32(buf[:4], uint32(len(domainEntries)))
	hasher.Write(buf[:4])

	for _, entry := range domainEntries {
		nameBytes := []byte(entry.Name)
		binary.BigEndian.PutUint32(buf[:4], uint32(len(nameBytes)))
		hasher.Write(buf[:4])
		hasher.Write(nameBytes)
		hasher.Write(entry.ObjectID[:])
		hasher.Write(entry.Owner[:])
		binary.BigEndian.PutUint64(buf[:], entry.ExpiryEpoch)
		hasher.Write(buf[:])
	}

	// Write signatures (sorted by ID for determinism)
	sortSignatures(signatures)
	binary.BigEndian.PutUint32(buf[:4], uint32(len(signatures)))
	hasher.Write(buf[:4])

	for _, s := range signatures {
		hasher.Write(s.id[:])
		binary.BigEndian.PutUint64(buf[:], s.version)
		hasher.Write(buf[:])
		hasher.Write(s.sig)
	}

	// Write total supply
	binary.BigEndian.PutUint64(buf[:], totalSupply)
	hasher.Write(buf[:])

	// Write coins_total (the sum of coin balances)
	binary.BigEndian.PutUint64(buf[:], coinsTotal)
	hasher.Write(buf[:])

	// Write issuance rate (per-epoch, millionths)
	binary.BigEndian.PutUint64(buf[:], issuanceRateMicro)
	hasher.Write(buf[:])

	// Write the opaque consensus regime state (length-prefixed).
	binary.BigEndian.PutUint32(buf[:4], uint32(len(epochState)))
	hasher.Write(buf[:4])
	hasher.Write(epochState)

	var checksum [32]byte
	hasher.Sum(checksum[:0])

	return checksum
}

// sortTrackerEntries sorts tracker entries by ID for deterministic checksum.
func sortTrackerEntries(entries []consensus.ObjectTrackerEntry) {
	sort.Slice(entries, func(i, j int) bool {
		return bytes.Compare(entries[i].ID[:], entries[j].ID[:]) < 0
	})
}

// sortDomainEntries sorts domain entries by name for deterministic ordering.
func sortDomainEntries(entries []state.DomainEntry) {
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name < entries[j].Name
	})
}

// CompressSnapshot compresses snapshot data using zstd.
func CompressSnapshot(data []byte) ([]byte, error) {
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault))
	if err != nil {
		return nil, fmt.Errorf("create encoder:\n%w", err)
	}
	defer encoder.Close()

	return encoder.EncodeAll(data, nil), nil
}

// DecompressSnapshot decompresses zstd-compressed snapshot data, refusing one that
// would expand beyond maxSnapshotSize: a few bytes can announce any size.
func DecompressSnapshot(data []byte) ([]byte, error) {
	decoder, err := zstd.NewReader(nil, zstd.WithDecoderMaxMemory(maxSnapshotSize))
	if err != nil {
		return nil, fmt.Errorf("create decoder:\n%w", err)
	}
	defer decoder.Close()

	return decoder.DecodeAll(data, nil)
}

// ApplySnapshot applies a snapshot to storage, replacing all objects. The snapshot is
// the word of a node this one cannot trust yet, so its whole structure is checked
// before anything reads or writes it, down to the objects and vertices it carries.
func ApplySnapshot(db *storage.Storage, data []byte) (*types.Snapshot, error) {
	if err := validation.VerifySnapshot(data); err != nil {
		return nil, err
	}

	snapshot := types.GetRootAsSnapshot(data, 0)

	// Reject any version other than the current one: a stale or future snapshot
	// would otherwise be silently mis-decoded against the current layout, so it
	// must fail loudly here instead.
	if v := snapshot.Version(); v != snapshotVersion {
		return nil, fmt.Errorf("unsupported snapshot version %d, expected %d", v, snapshotVersion)
	}

	// Verify checksum
	if err := verifyChecksum(data, snapshot); err != nil {
		return nil, fmt.Errorf("verify checksum:\n%w", err)
	}

	// Collect objects to write
	pairs := make([]storage.KeyValue, snapshot.ObjectsLength())
	var obj types.SnapshotObject

	for i := 0; i < snapshot.ObjectsLength(); i++ {
		if !snapshot.Objects(&obj, i) {
			return nil, fmt.Errorf("read object %d", i)
		}

		if err := checkObjectKey(obj.IdBytes()); err != nil {
			return nil, fmt.Errorf("object %d: %w", i, err)
		}

		pairs[i] = storage.KeyValue{
			Key:   obj.IdBytes(),
			Value: obj.DataBytes(),
		}
	}

	// Append eager signatures to the same batch (objsig: keys, distinct from objects)
	for _, s := range extractSignatures(snapshot) {
		pairs = append(pairs, storage.KeyValue{
			Key:   sigStorageKey(s.id),
			Value: encodeSigValue(s.version, s.sig),
		})
	}

	// Write all objects and signatures atomically
	if err := db.SetBatch(pairs); err != nil {
		return nil, fmt.Errorf("write objects:\n%w", err)
	}

	return snapshot, nil
}

// checkObjectKey bounds what a snapshot is allowed to write, mirroring
// collectObjects on the reading side: an object key is exactly 32 bytes and
// carries no consensus prefix. An applied snapshot's object keys are used as
// raw storage keys, so without this an entry could name ANY key in the
// receiver's database — the commit cursor, an epoch's frozen holder snapshot,
// the live validator set, the marker that tells a restart its state is its
// own — and a source would be writing consensus state directly into a node
// that has not verified a single byte of its snapshot yet. Refusing the whole
// snapshot rather than skipping the entry is the fail-closed direction: a
// snapshot shaped like this is corrupt or hostile, and neither should be half
// applied. No honest snapshot can be rejected here, because CreateSnapshot
// collects nothing else.
func checkObjectKey(key []byte) error {
	if len(key) != objectKeySize {
		return fmt.Errorf("key is %d bytes, want %d: not an object key", len(key), objectKeySize)
	}

	if isConsensusKey(key) {
		return fmt.Errorf("key %x is in the consensus namespace: a snapshot may not write consensus state", key[:4])
	}

	return nil
}

// sigStorageKey builds the objsig: storage key for an object ID.
func sigStorageKey(id [32]byte) []byte {
	k := make([]byte, len(prefixObjectSig)+32)
	copy(k, prefixObjectSig)
	copy(k[len(prefixObjectSig):], id[:])

	return k
}

// encodeSigValue encodes a signature store value: version_u64_BE(8) || sig(96).
func encodeSigValue(version uint64, sig []byte) []byte {
	val := make([]byte, 8+len(sig))
	binary.BigEndian.PutUint64(val[:8], version)
	copy(val[8:], sig)

	return val
}

// extractSignatures reads the eager per-object signatures from a snapshot.
// Malformed entries (wrong id or signature length) are skipped.
func extractSignatures(snapshot *types.Snapshot) []sigEntry {
	length := snapshot.SignaturesLength()
	if length == 0 {
		return nil
	}

	sigs := make([]sigEntry, 0, length)
	var s types.ObjectSig

	for i := 0; i < length; i++ {
		if !snapshot.Signatures(&s, i) {
			continue
		}

		idBytes := s.IdBytes()
		sigBytes := s.SigBytes()
		if len(idBytes) != 32 || len(sigBytes) != blsSignatureSize {
			continue
		}

		var e sigEntry
		copy(e.id[:], idBytes)
		e.version = s.Version()

		e.sig = make([]byte, blsSignatureSize)
		copy(e.sig, sigBytes)

		sigs = append(sigs, e)
	}

	return sigs
}

// verifyChecksum verifies the snapshot's integrity.
func verifyChecksum(data []byte, snapshot *types.Snapshot) error {
	storedChecksum := snapshot.ChecksumBytes()
	if len(storedChecksum) != 32 {
		return fmt.Errorf("invalid checksum length: %d", len(storedChecksum))
	}

	// Extract objects from snapshot (must copy bytes as FlatBuffers reuses buffer)
	objects := make([]objectEntry, snapshot.ObjectsLength())
	var obj types.SnapshotObject

	for i := 0; i < snapshot.ObjectsLength(); i++ {
		if !snapshot.Objects(&obj, i) {
			return fmt.Errorf("read object %d", i)
		}

		// Copy bytes to avoid FlatBuffers buffer reuse issues
		idBytes := obj.IdBytes()
		dataBytes := obj.DataBytes()

		id := make([]byte, len(idBytes))
		copy(id, idBytes)

		objData := make([]byte, len(dataBytes))
		copy(objData, dataBytes)

		objects[i] = objectEntry{
			id:   id,
			data: objData,
		}
	}

	// Extract validators
	validators := ExtractValidators(snapshot)

	// Extract tracker entries
	trackerEntries := ExtractTrackerEntries(snapshot)

	// Extract domain entries
	domainEntries := ExtractDomains(snapshot)
	sortDomainEntries(domainEntries)

	// Extract signatures
	signatures := extractSignatures(snapshot)

	// Sort and compute checksum
	sortObjects(objects)
	sortValidatorInfos(validators)
	computed := computeChecksumWithInfo(snapshot.Version(), snapshot.LastCommittedRound(), objects, validators, trackerEntries, domainEntries, signatures, snapshot.TotalSupply(), snapshot.CoinsTotal(), snapshot.IssuanceRateMicro(), snapshot.EpochStateBytes())

	// Compare
	if !bytes.Equal(computed[:], storedChecksum) {
		return fmt.Errorf("checksum mismatch")
	}

	return nil
}

// ExtractValidators extracts validators with addresses from a snapshot.
func ExtractValidators(snapshot *types.Snapshot) []*consensus.ValidatorInfo {
	validatorsData := snapshot.ValidatorsBytes()
	if len(validatorsData) == 0 {
		return nil
	}

	return decodeValidators(validatorsData)
}

// ExtractRegimeState returns the opaque consensus regime state carried in a
// snapshot, or nil when absent. The joiner passes it to
// consensus.WithSyncedRegimeState so it can resolve epochs past the first boundary.
func ExtractRegimeState(snapshot *types.Snapshot) []byte {
	data := snapshot.EpochStateBytes()
	if len(data) == 0 {
		return nil
	}

	out := make([]byte, len(data))
	copy(out, data)

	return out
}

// ExtractVertices extracts DAG vertices from a snapshot.
func ExtractVertices(snapshot *types.Snapshot) []consensus.VertexEntry {
	length := snapshot.VerticesLength()
	if length == 0 {
		return nil
	}

	entries := make([]consensus.VertexEntry, length)
	var v types.SnapshotVertex

	for i := 0; i < length; i++ {
		if !snapshot.Vertices(&v, i) {
			continue
		}

		// Copy data to avoid FlatBuffers buffer reuse
		data := v.DataBytes()
		dataCopy := make([]byte, len(data))
		copy(dataCopy, data)

		entries[i] = consensus.VertexEntry{
			Round:     v.Round(),
			Data:      dataCopy,
			Committed: v.Committed(),
		}
	}

	return entries
}

// decodeHash32 decodes a 32-byte slice into a consensus.Hash.
// If the slice is not exactly 32 bytes, it returns a zero hash.
func decodeHash32(b []byte) consensus.Hash {
	var h consensus.Hash
	if len(b) == 32 {
		copy(h[:], b)
	}
	return h
}

// ExtractTrackerEntries extracts object tracker entries from a snapshot.
func ExtractTrackerEntries(snapshot *types.Snapshot) []consensus.ObjectTrackerEntry {
	length := snapshot.ObjectVersionsLength()
	if length == 0 {
		return nil
	}

	entries := make([]consensus.ObjectTrackerEntry, length)
	var v types.ObjectVersion

	for i := 0; i < length; i++ {
		if !snapshot.ObjectVersions(&v, i) {
			continue
		}

		entries[i] = consensus.ObjectTrackerEntry{
			ID:          decodeHash32(v.IdBytes()),
			Version:     v.Version(),
			Replication: v.Replication(),
			Fees:        v.Fees(),
			ParentKind:  v.ParentKind(),
			Parent:      decodeHash32(v.ParentBytes()),
			ChildCount:  v.ChildCount(),
		}
	}

	return entries
}

// ExtractDomains extracts domain entries from a snapshot.
func ExtractDomains(snapshot *types.Snapshot) []state.DomainEntry {
	length := snapshot.DomainsLength()
	if length == 0 {
		return nil
	}

	entries := make([]state.DomainEntry, length)
	var dom types.SnapshotDomain

	for i := 0; i < length; i++ {
		if !snapshot.Domains(&dom, i) {
			continue
		}

		entries[i].Name = string(dom.Name())

		if idBytes := dom.ObjectIdBytes(); len(idBytes) == 32 {
			copy(entries[i].ObjectID[:], idBytes)
		}

		if ownerBytes := dom.OwnerBytes(); len(ownerBytes) == 32 {
			copy(entries[i].Owner[:], ownerBytes)
		}

		entries[i].ExpiryEpoch = dom.ExpiryEpoch()
	}

	return entries
}
