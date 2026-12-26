package validation

import (
	"math/rand/v2"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"
)

// honestMessages is how many random messages of each type are checked.
const honestMessages = 3000

// writer writes random messages with the builder every honest Go node uses.
type writer struct {
	*rand.Rand
	b *flatbuffers.Builder // b is the message being written
}

// message returns a random message of the given shape.
func (w *writer) message(shape *tableShape) []byte {
	outer := w.b
	defer func() { w.b = outer }()

	w.b = flatbuffers.NewBuilder(256)
	w.b.Finish(w.table(shape))

	return w.b.FinishedBytes()
}

// table writes a table in which every optional field may be absent, and returns where
// it is. What its fields point to is written first, as the format requires.
func (w *writer) table(shape *tableShape) flatbuffers.UOffsetT {
	content := make([]flatbuffers.UOffsetT, len(shape.fields))
	present := make([]bool, len(shape.fields))

	for i := range shape.fields {
		f := &shape.fields[i]
		present[i] = f.required || w.IntN(2) == 0

		if present[i] && f.kind != scalarField {
			content[i] = w.pointed(f)
		}
	}

	w.b.StartObject(len(shape.fields))
	for i := range shape.fields {
		switch f := &shape.fields[i]; {
		case !present[i]:
		case f.kind != scalarField:
			w.b.PrependUOffsetTSlot(i, content[i], 0)
		default:
			w.scalar(i, f.size)
		}
	}

	return w.b.EndObject()
}

// scalar writes a number of the given width in slot i.
func (w *writer) scalar(i int, size uint64) {
	switch size {
	case 1:
		w.b.PrependByteSlot(i, 1, 0)
	case 2:
		w.b.PrependUint16Slot(i, 1, 0)
	case 4:
		w.b.PrependUint32Slot(i, 1, 0)
	default:
		w.b.PrependUint64Slot(i, 1, 0)
	}
}

// pointed writes what a field that is not a number points to.
func (w *writer) pointed(f *field) flatbuffers.UOffsetT {
	switch {
	case f.kind == tableField:
		return w.table(f.shape)

	case f.kind == tablesField:
		tables := make([]flatbuffers.UOffsetT, w.IntN(4))
		for i := range tables {
			tables[i] = w.table(f.shape)
		}

		return offsets(w.b, tables)

	case f.shape != nil:
		return w.b.CreateByteVector(w.message(f.shape))

	case f.exactly != 0:
		return w.b.CreateByteVector(make([]byte, f.exactly))
	}

	count := w.IntN(40)
	w.b.StartVector(int(f.size), count, int(f.size))
	w.b.Pad(count * int(f.size))

	return w.b.EndVector(count)
}

// TestVerify_AcceptsWhateverTheBuilderWrites checks no honest message is refused,
// whichever of its fields it leaves out: the builder lays a table out differently, and
// shares its description with others, depending on them.
func TestVerify_AcceptsWhateverTheBuilderWrites(t *testing.T) {
	for _, shape := range []*tableShape{objectShape, transactionShape, attestedTxShape, vertexShape, snapshotShape} {
		t.Run(shape.name, func(t *testing.T) {
			w := &writer{Rand: rand.New(rand.NewPCG(1, 2))}

			refused := 0
			for i := range honestMessages {
				if err := verifyMessage(w.message(shape), shape); err != nil {
					if refused++; refused == 1 {
						t.Errorf("message %d refused: %v", i, err)
					}
				}
			}

			if refused > 0 {
				t.Errorf("%d honest messages refused out of %d", refused, honestMessages)
			}
		})
	}
}
