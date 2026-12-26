package validation

import (
	"encoding/binary"
	"fmt"
	"math"
)

const (
	// offsetSize is the width of a FlatBuffers offset, and of a vector's length.
	offsetSize = 4

	// slotSize is the width of one vtable entry.
	slotSize = 2

	// vtableHeaderSize is what a vtable holds before its slots: its own size, then
	// the size of the table it describes.
	vtableHeaderSize = 2 * slotSize

	// maxMessageBytes is the largest message FlatBuffers can address: its readers
	// compute positions on signed 32-bit offsets.
	maxMessageBytes = math.MaxInt32

	// framingAllowance is how many bytes a message may hold beyond twice what its
	// fields occupy: the vtables, which many tables share, and the padding of a
	// message too small to average it out.
	framingAllowance = 1024
)

// VerifyVertex checks the whole structure of a serialized vertex received from
// outside. Once it returns nil, reading any field of the vertex, at any depth,
// cannot panic, and rebuilding it costs memory in proportion to its size.
//
// FlatBuffers readers check nothing: a field that points outside the message panics,
// a length nobody backed with bytes reserves gigabytes, and tables that overlap make
// a small message rebuild into an enormous one. Go cannot recover from running out of
// memory, so catching the panic of a failed read would not be enough. The verdict
// depends on the bytes alone, so every node reaches the same one.
func VerifyVertex(data []byte) error {
	return verifyMessage(data, vertexShape)
}

// VerifyAttestedTx checks the whole structure of a serialized attested transaction,
// with the same guarantee as VerifyVertex.
func VerifyAttestedTx(data []byte) error {
	return verifyMessage(data, attestedTxShape)
}

// VerifyTx checks the whole structure of a serialized raw transaction, with the same
// guarantee as VerifyVertex.
func VerifyTx(data []byte) error {
	return verifyMessage(data, transactionShape)
}

// VerifyObject checks the whole structure of a serialized object, with the same
// guarantee as VerifyVertex.
func VerifyObject(data []byte) error {
	return verifyMessage(data, objectShape)
}

// VerifySnapshot checks the whole structure of a serialized snapshot, the objects and
// vertices it carries included, with the same guarantee as VerifyVertex.
func VerifySnapshot(data []byte) error {
	return verifyMessage(data, snapshotShape)
}

// verifier walks one message and checks every byte its readers will follow.
type verifier struct {
	data []byte // data is the message under verification
	room uint64 // room is how many bytes tables and vectors may still occupy

	// content is how many bytes the tables read so far would take with every field
	// written out and no padding. Unlike their place in the message, it depends only on
	// what they say: a transaction counts the same alone, wrapped, or rebuilt inside a
	// vertex by a node that writes the fields its author left out. A limit set on it
	// therefore gets the same answer from every node, at every door.
	content uint64
}

// verifyMessage checks that data is a well-formed message whose root is shape.
//
// Tables and vectors may not occupy more bytes in total than the message holds. That
// one budget rules out overlaps, which are what lets a small message expand, and it
// bounds the walk itself. Vtables are left out of it: honest builders share them.
//
// Conversely, a message much larger than its fields is refused: its identity does not
// cover bytes no field refers to, so a relay could otherwise swell it at will.
func verifyMessage(data []byte, shape *tableShape) error {
	total := uint64(len(data))
	if total > maxMessageBytes {
		return fmt.Errorf("malformed %s: %d bytes is beyond what the format addresses", shape.name, total)
	}

	v := &verifier{data: data, room: total}

	root, err := v.follow(0)
	if err != nil {
		return fmt.Errorf("malformed %s:\n%w", shape.name, err)
	}

	if err := v.checkTable(root, shape); err != nil {
		return fmt.Errorf("malformed %s:\n%w", shape.name, err)
	}

	if used := total - v.room; total > 2*used+framingAllowance {
		return fmt.Errorf("malformed %s: its fields occupy %d bytes out of %d", shape.name, used, total)
	}

	return nil
}

// checkTable checks the table at pos and everything it leads to.
func (v *verifier) checkTable(pos uint64, shape *tableShape) error {
	t, err := v.openTable(pos, shape)
	if err != nil {
		return fmt.Errorf("%s: %w", shape.name, err)
	}

	before := v.content
	v.content += offsetSize

	for i := range shape.fields {
		f := &shape.fields[i]
		v.content += f.writtenOut()

		at, present := t.locate(i)
		if !present {
			if f.required {
				return fmt.Errorf("%s.%s is missing", shape.name, f.name)
			}

			continue
		}

		if err := v.checkField(t.pos+at, f); err != nil {
			return fmt.Errorf("%s.%s: %w", shape.name, f.name, err)
		}
	}

	if content := v.content - before; shape.atMost != 0 && content > shape.atMost {
		return fmt.Errorf("%s of %d bytes, the limit is %d", shape.name, content, shape.atMost)
	}

	return nil
}

// openedTable is a table whose own bytes and vtable are known to be readable.
type openedTable struct {
	pos   uint64 // pos is where the table starts
	slots []byte // slots are the vtable's entries, one per field it describes
}

// openTable checks the bytes of the table at pos and of the vtable it names.
//
// How far the table extends is measured from its fields. The size its vtable declares
// proves nothing: the Go builder gives one vtable to all the tables whose fields are at
// the same places, even when the last field is wider in one than in another.
func (v *verifier) openTable(pos uint64, shape *tableShape) (openedTable, error) {
	vtable, err := v.vtableOf(pos)
	if err != nil {
		return openedTable{}, err
	}

	slots := vtable[vtableHeaderSize:]
	if count := len(slots) / slotSize; count > len(shape.fields) {
		return openedTable{}, fmt.Errorf("%d fields described, the schema has %d", count, len(shape.fields))
	}

	t := openedTable{pos: pos, slots: slots}
	size := uint64(offsetSize)

	for i := range shape.fields {
		at, present := t.locate(i)
		if !present {
			continue
		}

		if at < offsetSize {
			return openedTable{}, fmt.Errorf("%s is stored over the table's header", shape.fields[i].name)
		}

		size = max(size, at+shape.fields[i].inlineSize())
	}

	return t, v.claim(pos, size)
}

// vtableOf returns the bytes of the vtable named by the table at pos.
func (v *verifier) vtableOf(pos uint64) ([]byte, error) {
	if !v.holds(pos, offsetSize) {
		return nil, fmt.Errorf("table outside the message")
	}

	// The distance to the vtable is signed: a vtable may come before or after.
	start := int64(pos) - int64(int32(binary.LittleEndian.Uint32(v.data[pos:])))
	if start < 0 || !v.holds(uint64(start), vtableHeaderSize) {
		return nil, fmt.Errorf("vtable outside the message")
	}

	size := uint64(binary.LittleEndian.Uint16(v.data[start:]))
	if size < vtableHeaderSize || size%slotSize != 0 || !v.holds(uint64(start), size) {
		return nil, fmt.Errorf("vtable of %d bytes", size)
	}

	return v.data[start : uint64(start)+size], nil
}

// locate returns where field i is stored within its table, or false when the message
// leaves the field to its default.
func (t openedTable) locate(i int) (uint64, bool) {
	if i*slotSize >= len(t.slots) {
		return 0, false
	}

	at := uint64(binary.LittleEndian.Uint16(t.slots[i*slotSize:]))

	return at, at != 0
}

// checkField checks what the field stored at pos leads to. A scalar leads nowhere:
// its bytes are the table's own.
func (v *verifier) checkField(pos uint64, f *field) error {
	if f.kind == scalarField {
		return nil
	}

	target, err := v.follow(pos)
	if err != nil {
		return err
	}

	switch f.kind {
	case tableField:
		return v.checkTable(target, f.shape)
	case tablesField:
		return v.checkTables(target, f.shape)
	default:
		return v.checkVector(target, f)
	}
}

// checkVector checks a vector of scalars, and the message inside it when it holds one.
func (v *verifier) checkVector(pos uint64, f *field) error {
	start, count, err := v.openVector(pos, f.size)
	if err != nil {
		return err
	}

	if f.exactly != 0 && count != f.exactly {
		return fmt.Errorf("%d elements, want %d", count, f.exactly)
	}

	if f.shape == nil {
		return nil
	}

	end := start + count

	return verifyMessage(v.data[start:end:end], f.shape)
}

// checkTables checks a vector of tables and each of its tables.
func (v *verifier) checkTables(pos uint64, shape *tableShape) error {
	start, count, err := v.openVector(pos, offsetSize)
	if err != nil {
		return err
	}

	for i := uint64(0); i < count; i++ {
		table, err := v.follow(start + i*offsetSize)
		if err != nil {
			return err
		}

		if err := v.checkTable(table, shape); err != nil {
			return err
		}
	}

	return nil
}

// openVector checks the bytes of the vector at pos and returns where its elements
// start and how many there are.
func (v *verifier) openVector(pos, elementSize uint64) (start, count uint64, err error) {
	if !v.holds(pos, offsetSize) {
		return 0, 0, fmt.Errorf("vector outside the message")
	}

	count = uint64(binary.LittleEndian.Uint32(v.data[pos:]))
	v.content += count * elementSize

	return pos + offsetSize, count, v.claim(pos, offsetSize+count*elementSize)
}

// follow reads the offset stored at pos and returns the position it leads to, which
// the caller still has to check.
func (v *verifier) follow(pos uint64) (uint64, error) {
	if !v.holds(pos, offsetSize) {
		return 0, fmt.Errorf("offset outside the message")
	}

	return pos + uint64(binary.LittleEndian.Uint32(v.data[pos:])), nil
}

// holds reports whether size bytes from pos are inside the message.
func (v *verifier) holds(pos, size uint64) bool {
	total := uint64(len(v.data))

	return pos <= total && size <= total-pos
}

// claim checks that size bytes from pos are inside the message and takes them out of
// the room left for tables and vectors.
func (v *verifier) claim(pos, size uint64) error {
	if !v.holds(pos, size) {
		return fmt.Errorf("%d bytes at %d do not fit in the message", size, pos)
	}

	if size > v.room {
		return fmt.Errorf("fields overlap")
	}

	v.room -= size

	return nil
}
