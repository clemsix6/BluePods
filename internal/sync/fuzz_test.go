package sync

import (
	"context"
	"encoding/binary"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/consensus"
	"BluePods/internal/state"
	"BluePods/internal/storage"
	"BluePods/internal/types"
	"BluePods/test/fuzzguard"
)

// fuzzStorage opens a storage that lives as long as the target.
func fuzzStorage(f *testing.F) *storage.Storage {
	f.Helper()

	db, err := storage.New(f.TempDir())
	if err != nil {
		f.Fatalf("storage: %v", err)
	}
	f.Cleanup(func() { db.Close() })

	return db
}

// FuzzSnapshotRequest checks what any client can send: a request with no known tag
// is tried as a snapshot request before anything else is known about it.
func FuzzSnapshotRequest(f *testing.F) {
	manager := NewSnapshotManager(fuzzStorage(f), nil)

	f.Add([]byte{})
	f.Add([]byte{0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0})
	f.Add(buildSnapshotRequest(1))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzguard.Bounded(t, data, func() {
			if IsSnapshotRequest(data) {
				_, _ = HandleSnapshotRequest(data, manager)
			}
		})
	})
}

// FuzzBufferedVertex checks the buffer that keeps gossiped vertices, unread, while
// a node synchronizes.
func FuzzBufferedVertex(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0})

	f.Fuzz(func(t *testing.T, data []byte) {
		buffer := NewVertexBuffer()

		fuzzguard.Bounded(t, data, func() {
			buffer.Add(data)
			buffer.GetSince(0)
		})
	})
}

// answer is a peer that replies to every request with the same bytes.
type answer []byte

// Request returns the canned reply.
func (a answer) Request(context.Context, []byte) ([]byte, error) { return a, nil }

// FuzzSnapshotResponse checks the reply a joining node gets from the peer it asked,
// before the snapshot inside it is even decompressed.
func FuzzSnapshotResponse(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0})

	compressed, err := CompressSnapshot([]byte("snapshot"))
	if err != nil {
		f.Fatalf("compress: %v", err)
	}
	f.Add(buildSnapshotResponse(1, compressed))

	f.Fuzz(func(t *testing.T, data []byte) {
		requestID.Store(0)

		_, _ = RequestSnapshot(answer(data))
	})
}

// reseal gives a snapshot the checksum of its own content, as its sender can. It
// reports whether the buffer is readable enough.
func reseal(data []byte) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()

	s := types.GetRootAsSnapshot(data, 0)
	objects := make([]objectEntry, s.ObjectsLength())

	var object types.SnapshotObject
	for i := range objects {
		s.Objects(&object, i)
		objects[i] = objectEntry{id: object.IdBytes(), data: object.DataBytes()}
	}

	validators, domains := ExtractValidators(s), ExtractDomains(s)
	sortObjects(objects)
	sortValidatorInfos(validators)
	sortDomainEntries(domains)

	sum := computeChecksumWithInfo(s.Version(), s.LastCommittedRound(), objects, validators, ExtractTrackerEntries(s),
		domains, extractSignatures(s), s.TotalSupply(), s.CoinsTotal(), s.IssuanceRateMicro(), s.EpochStateBytes())
	copy(s.ChecksumBytes(), sum[:])

	return true
}

// snapshotVectors are the vtable slots of a snapshot's lists of tables.
var snapshotVectors = []flatbuffers.VOffsetT{8, 14, 16, 18, 20}

// inflate returns a copy of a snapshot whose list at slot announces far more entries
// than the bytes hold, or the snapshot itself when it has no such list.
func inflate(snapshot []byte, slot flatbuffers.VOffsetT) []byte {
	out := append([]byte{}, snapshot...)
	table := types.GetRootAsSnapshot(out, 0).Table()

	offset := flatbuffers.UOffsetT(table.Offset(slot))
	if offset == 0 {
		return out
	}
	binary.LittleEndian.PutUint32(out[table.Vector(offset)-flatbuffers.SizeUOffsetT:], 1<<18)

	return out
}

// FuzzApplySnapshot checks a decompressed snapshot: applying it, then everything a
// joining node extracts from it before it has verified who sent it. Each input is
// tried as it is, then with the checksum its sender would give it.
func FuzzApplySnapshot(f *testing.F) {
	db := fuzzStorage(f)

	object := [32]byte{0x01}
	if err := db.Set(object[:], []byte("object")); err != nil {
		f.Fatalf("store object: %v", err)
	}

	snapshot, err := CreateSnapshot(db, 3,
		[]*consensus.ValidatorInfo{{Pubkey: consensus.Hash{0x02}, QUICAddr: "127.0.0.1:1"}},
		[]consensus.VertexEntry{{Round: 1, Data: []byte("vertex")}},
		[]consensus.ObjectTrackerEntry{{ID: object, Version: 1}},
		[]state.DomainEntry{{Name: "name", ObjectID: object}}, 10, 10, 0, make([]byte, 17))
	if err != nil {
		f.Fatalf("create snapshot: %v", err)
	}

	f.Add([]byte{})
	f.Add([]byte{0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0})
	f.Add(snapshot)
	for _, slot := range snapshotVectors {
		f.Add(inflate(snapshot, slot))
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzguard.Bounded(t, data, func() { applyAndExtract(db, append([]byte{}, data...)) })

		sealed := append([]byte{}, data...)
		if reseal(sealed) {
			fuzzguard.Bounded(t, data, func() { applyAndExtract(db, sealed) })
		}
	})
}

// applyAndExtract applies a snapshot, then reads out of it what a joining node does.
func applyAndExtract(db *storage.Storage, data []byte) {
	applied, err := ApplySnapshot(db, data)
	if err != nil {
		return
	}

	ExtractVertices(applied)
	ExtractValidators(applied)
	ExtractTrackerEntries(applied)
	ExtractDomains(applied)
	ExtractRegimeState(applied)
}
