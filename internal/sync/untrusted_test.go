package sync

import (
	"encoding/binary"
	"runtime"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/consensus"
	"BluePods/internal/types"
)

// TestVertexBuffer_RefusesMalformed checks the buffer that keeps gossip during a
// synchronization keeps only whole vertices: it is read back when the node goes live.
func TestVertexBuffer_RefusesMalformed(t *testing.T) {
	whole := buildTestVertex(1)

	hostile := map[string][]byte{
		"nothing":                    nil,
		"offset outside the message": {0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0},
		"cut vertex":                 whole[:len(whole)/2],
	}

	buffer := NewVertexBuffer()
	for name, data := range hostile {
		if buffer.Add(data) {
			t.Errorf("%s was kept as a vertex", name)
		}
	}

	if buffer.Len() != 0 {
		t.Fatalf("%d malformed vertices kept", buffer.Len())
	}

	if !buffer.Add(whole) {
		t.Fatal("whole vertex refused")
	}
}

// TestApplySnapshot_RefusesMalformed checks a snapshot is refused whole when any part
// of it is malformed, before an object of it is written. The vertices are not covered
// by its checksum, so nothing but the structure check stands in their way.
func TestApplySnapshot_RefusesMalformed(t *testing.T) {
	object := [32]byte{1}
	entries := func(data []byte) []objectEntry { return []objectEntry{{id: object[:], data: data}} }
	vertices := func(data []byte) []consensus.VertexEntry { return []consensus.VertexEntry{{Round: 1, Data: data}} }
	whole := buildTestObject(object, 1, nil)

	hostile := map[string][]byte{
		"nothing": nil,
		"object": buildSnapshot(1, entries([]byte("not an object")), nil,
			vertices(buildTestVertex(1)), nil, nil, nil, 0, 0, 0, nil),
		"vertex": buildSnapshot(1, entries(whole), nil,
			vertices([]byte("not a vertex")), nil, nil, nil, 0, 0, 0, nil),
		"announced objects": announceObjects(buildSnapshot(1, entries(whole), nil,
			vertices(buildTestVertex(1)), nil, nil, nil, 0, 0, 0, nil), 1<<18),
	}

	for name, data := range hostile {
		t.Run(name, func(t *testing.T) {
			db, cleanup := createTestStorage(t)
			defer cleanup()

			if _, err := ApplySnapshot(db, data); err == nil {
				t.Fatal("malformed snapshot applied")
			}

			if got, _ := db.Get(object[:]); len(got) > 0 {
				t.Fatal("an object of a refused snapshot was written")
			}
		})
	}
}

// announceObjects makes a snapshot's object list announce count entries.
func announceObjects(snapshot []byte, count uint32) []byte {
	const objectsSlot = 8

	table := types.GetRootAsSnapshot(snapshot, 0).Table()
	list := table.Vector(flatbuffers.UOffsetT(table.Offset(objectsSlot)))
	binary.LittleEndian.PutUint32(snapshot[list-flatbuffers.SizeUOffsetT:], count)

	return snapshot
}

// TestDecompressSnapshot_RefusesBomb checks a few kilobytes cannot make a joining node
// write out more than the largest snapshot it accepts.
func TestDecompressSnapshot_RefusesBomb(t *testing.T) {
	bomb := zstdBomb(maxSnapshotSize/zstdBlockSize + 1)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := DecompressSnapshot(bomb)
	runtime.ReadMemStats(&after)

	if err == nil {
		t.Fatal("snapshot beyond the size limit accepted")
	}

	if spent := after.TotalAlloc - before.TotalAlloc; spent > 64<<20 {
		t.Fatalf("refusing %d bytes allocated %d", len(bomb), spent)
	}

	small, err := DecompressSnapshot(zstdBomb(2))
	if err != nil || len(small) != 2*zstdBlockSize {
		t.Fatalf("the same frame within the limit gave %d bytes: %v", len(small), err)
	}
}

// zstdBlockSize is the most bytes one zstd block can stand for.
const zstdBlockSize = 128 << 10

// zstdBomb writes a valid zstd frame whose blocks each repeat one byte as many times
// as a block can: a header giving the decoded size, then four bytes per block.
func zstdBomb(blocks int) []byte {
	const (
		sizeOnEightBytes = 0xC0    // frame descriptor announcing the decoded size
		oneMegabyte      = 10 << 3 // window the decoder must keep
		lastBlock        = 1       // set on the block that ends the frame
		repeatedByte     = 1 << 1  // block type standing for one byte, repeated
	)

	frame := []byte{0x28, 0xB5, 0x2F, 0xFD, sizeOnEightBytes, oneMegabyte}
	frame = binary.LittleEndian.AppendUint64(frame, uint64(blocks)*zstdBlockSize)

	for i := 1; i <= blocks; i++ {
		header := uint32(repeatedByte | zstdBlockSize<<3)
		if i == blocks {
			header |= lastBlock
		}

		frame = append(frame, byte(header), byte(header>>8), byte(header>>16), 0)
	}

	return frame
}
