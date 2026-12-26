package consensus

import (
	"math/rand"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/types"
)

// looseWriter writes transactions a FlatBuffers library accepts but no builder of this
// repository emits: any field may be absent, empty, or set to its default value.
type looseWriter struct {
	b   *flatbuffers.Builder // b receives the bytes
	rng *rand.Rand           // rng decides each field
}

// bytes writes a byte vector of the given size, an empty one, or none.
func (w looseWriter) bytes(size int) flatbuffers.UOffsetT {
	switch w.rng.Intn(4) {
	case 0:
		return 0
	case 1:
		return w.b.CreateByteVector(nil)
	default:
		return w.b.CreateByteVector(fixtureBytes(byte(w.rng.Intn(256)), size))
	}
}

// tables writes a vector of up to three tables, or none.
func (w looseWriter) tables(write func() flatbuffers.UOffsetT) flatbuffers.UOffsetT {
	count := w.rng.Intn(5) - 1
	if count < 0 {
		return 0
	}

	offsets := make([]flatbuffers.UOffsetT, count)
	for i := range offsets {
		offsets[i] = write()
	}

	w.b.StartVector(flatbuffers.SizeUOffsetT, count, flatbuffers.SizeUOffsetT)
	for _, off := range offsets {
		w.b.PrependUOffsetT(off)
	}

	return w.b.EndVector(count)
}

// table writes a table in a random field order: the given offsets, absent ones left out,
// and scalars of the given sizes.
func (w looseWriter) table(slots int, offsets map[int]flatbuffers.UOffsetT, scalars map[int]int) flatbuffers.UOffsetT {
	w.b.StartObject(slots)

	for _, slot := range w.rng.Perm(slots) {
		if off := offsets[slot]; off != 0 {
			w.b.PrependUOffsetTSlot(slot, off, 0)
		}
		if size := scalars[slot]; size != 0 {
			w.scalar(slot, size)
		}
	}

	return w.b.EndObject()
}

// scalar leaves a slot out, or writes a value in it, the default included.
func (w looseWriter) scalar(slot, size int) {
	if w.rng.Intn(3) == 0 {
		return
	}

	value := w.rng.Intn(3)
	switch size {
	case 1:
		w.b.PrependByte(byte(value))
	case 2:
		w.b.PrependUint16(uint16(value))
	case 4:
		w.b.PrependUint32(uint32(value))
	default:
		w.b.PrependUint64(uint64(value))
	}
	w.b.Slot(slot)
}

// attestedTx writes an attested transaction. The slots below follow types/*.fbs.
func (w looseWriter) attestedTx() []byte {
	tx := w.transaction()
	objects := w.tables(func() flatbuffers.UOffsetT {
		return w.table(7, map[int]flatbuffers.UOffsetT{0: w.bytes(32), 2: w.bytes(32), 4: w.bytes(9)}, map[int]int{1: 8, 3: 2, 5: 8, 6: 1})
	})
	proofs := w.tables(func() flatbuffers.UOffsetT {
		return w.table(3, map[int]flatbuffers.UOffsetT{0: w.bytes(32), 1: w.bytes(96), 2: w.bytes(3)}, nil)
	})

	w.b.Finish(w.table(4, map[int]flatbuffers.UOffsetT{0: tx, 1: objects, 2: proofs}, map[int]int{3: 8}))

	return w.b.FinishedBytes()
}

// transaction writes the inner transaction, deprecated field included.
func (w looseWriter) transaction() flatbuffers.UOffsetT {
	ref := func() flatbuffers.UOffsetT {
		return w.table(3, map[int]flatbuffers.UOffsetT{0: w.bytes(32), 2: w.bytes(7)}, map[int]int{1: 8})
	}
	operation := func() flatbuffers.UOffsetT {
		return w.table(6, map[int]flatbuffers.UOffsetT{1: w.bytes(32), 3: w.bytes(32), 4: w.bytes(7)}, map[int]int{0: 1, 2: 1, 5: 4})
	}

	offsets := map[int]flatbuffers.UOffsetT{
		0: w.bytes(32), 1: w.tables(ref), 2: w.tables(ref), 3: w.replications(), 4: w.bytes(32), 5: w.bytes(64),
		6: w.bytes(32), 7: w.bytes(5), 8: w.bytes(11), 11: w.bytes(32), 12: w.bytes(32), 13: w.bytes(64),
		15: w.bytes(64), 16: w.tables(operation),
	}

	return w.table(17, offsets, map[int]int{9: 2, 10: 8, 14: 8})
}

// replications writes the replication of each created object, an empty vector, or none.
func (w looseWriter) replications() flatbuffers.UOffsetT {
	count := w.rng.Intn(4) - 1
	if count < 0 {
		return 0
	}

	types.TransactionStartCreatedObjectsReplicationVector(w.b, count)
	for range count {
		w.b.PrependUint16(uint16(w.rng.Intn(3)))
	}

	return w.b.EndVector(count)
}
