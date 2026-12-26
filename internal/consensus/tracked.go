package consensus

import (
	"encoding/binary"
	"fmt"
)

const (
	// trackedSize is the encoded size of what every tracking entry holds.
	trackedSize = 8 + 2 + 8 + 1 + 32 + 4

	// replicatedFieldsSize is the encoded size of what the entry of a replicated
	// object holds besides.
	replicatedFieldsSize = 32 + 8 + 8 + 8 + 4
)

// tracked is one tracking entry: what every node knows of an object, whether or not
// it holds its body. The last five fields exist for replicated objects only: every
// node reads those of a singleton in its body.
type tracked struct {
	version     uint64 // version is the current version
	replication uint16 // replication is the number of holders, zero for a singleton
	fees        uint64 // fees is the storage deposit
	parentKind  byte   // parentKind says what parent names: keyRootKind or objectParentKind
	parent      Hash   // parent is the owner's key or the parent object's ID
	childCount  uint32 // childCount is the number of objects tracked under this one
	contentHash Hash   // contentHash is attest.ContentHash of the body, zero while nobody can tell
	createdAt   uint64 // createdAt is the date of the creation, zero while no date is known
	modifiedAt  uint64 // modifiedAt is the date of the last change, zero while no date is known
	draw        uint64 // draw is the value that designates the holders, zero until the object is drawn
	drawEpoch   uint32 // drawEpoch is the epoch of the draw, zero until the object is drawn
}

// encode returns the stored form of the entry, whose length follows from the
// replication alone.
func (t tracked) encode() []byte {
	out := make([]byte, 0, trackedSize+replicatedFieldsSize)

	out = binary.LittleEndian.AppendUint64(out, t.version)
	out = binary.LittleEndian.AppendUint16(out, t.replication)
	out = binary.LittleEndian.AppendUint64(out, t.fees)
	out = append(out, t.parentKind)
	out = append(out, t.parent[:]...)
	out = binary.LittleEndian.AppendUint32(out, t.childCount)

	return append(out, t.replicatedFields()...)
}

// decodeTracked reads a stored entry back. It refuses any length but the exact one.
func decodeTracked(value []byte) (tracked, error) {
	if len(value) < trackedSize {
		return tracked{}, fmt.Errorf("tracking entry of %d bytes, want at least %d", len(value), trackedSize)
	}

	t := tracked{
		version:     binary.LittleEndian.Uint64(value[:8]),
		replication: binary.LittleEndian.Uint16(value[8:10]),
		fees:        binary.LittleEndian.Uint64(value[10:18]),
		parentKind:  value[18],
		parent:      Hash(value[19:51]),
		childCount:  binary.LittleEndian.Uint32(value[51:trackedSize]),
	}

	if err := t.setReplicatedFields(value[trackedSize:]); err != nil {
		return tracked{}, err
	}

	return t, nil
}

// replicatedFields returns the encoded end of the entry, nil for a singleton.
func (t tracked) replicatedFields() []byte {
	if t.replication == 0 {
		return nil
	}

	out := make([]byte, 0, replicatedFieldsSize)

	out = append(out, t.contentHash[:]...)
	out = binary.LittleEndian.AppendUint64(out, t.createdAt)
	out = binary.LittleEndian.AppendUint64(out, t.modifiedAt)
	out = binary.LittleEndian.AppendUint64(out, t.draw)

	return binary.LittleEndian.AppendUint32(out, t.drawEpoch)
}

// setReplicatedFields reads what replicatedFields returned, given the replication.
func (t *tracked) setReplicatedFields(data []byte) error {
	want := 0
	if t.replication > 0 {
		want = replicatedFieldsSize
	}

	if len(data) != want {
		return fmt.Errorf("an object with %d holders ends with %d bytes, want %d", t.replication, len(data), want)
	}

	if want == 0 {
		return nil
	}

	t.contentHash = Hash(data[:32])
	t.createdAt = binary.LittleEndian.Uint64(data[32:40])
	t.modifiedAt = binary.LittleEndian.Uint64(data[40:48])
	t.draw = binary.LittleEndian.Uint64(data[48:56])
	t.drawEpoch = binary.LittleEndian.Uint32(data[56:])

	return nil
}

// ObjectTrackerEntry is a tracking entry with the object it is about, as snapshots,
// fingerprints and scans read it.
type ObjectTrackerEntry struct {
	ID          Hash   // ID is the 32-byte object identifier
	Version     uint64 // Version is the current version number
	Replication uint16 // Replication is the number of holders for this object
	Fees        uint64 // Fees is the storage deposit set at creation
	ParentKind  byte   // ParentKind is keyRootKind (Parent is an Ed25519 key) or objectParentKind (Parent is another tracked object's ID)
	Parent      Hash   // Parent is the parent reference: a key under KeyRoot, an object ID under ObjectParent
	ChildCount  uint32 // ChildCount is the number of ObjectParent children currently tracked under this object
	ContentHash Hash   // ContentHash is the hash of the kind and content of a replicated object, zero while nobody can tell
	CreatedAt   uint64 // CreatedAt is the creation date of a replicated object
	ModifiedAt  uint64 // ModifiedAt is the date of the last change of a replicated object
	Draw        uint64 // Draw is the value that designates the holders of a replicated object
	DrawEpoch   uint32 // DrawEpoch is the epoch Draw was drawn in
}

// newObjectTrackerEntry names the object a tracking entry is about.
func newObjectTrackerEntry(id Hash, t tracked) ObjectTrackerEntry {
	return ObjectTrackerEntry{
		ID:          id,
		Version:     t.version,
		Replication: t.replication,
		Fees:        t.fees,
		ParentKind:  t.parentKind,
		Parent:      t.parent,
		ChildCount:  t.childCount,
		ContentHash: t.contentHash,
		CreatedAt:   t.createdAt,
		ModifiedAt:  t.modifiedAt,
		Draw:        t.draw,
		DrawEpoch:   t.drawEpoch,
	}
}

// tracked returns the tracking entry without its object.
func (e ObjectTrackerEntry) tracked() tracked {
	return tracked{
		version:     e.Version,
		replication: e.Replication,
		fees:        e.Fees,
		parentKind:  e.ParentKind,
		parent:      e.Parent,
		childCount:  e.ChildCount,
		contentHash: e.ContentHash,
		createdAt:   e.CreatedAt,
		modifiedAt:  e.ModifiedAt,
		draw:        e.Draw,
		drawEpoch:   e.DrawEpoch,
	}
}

// ReplicatedFields returns the fields only a replicated object has, encoded as they
// are stored, and nil for a singleton.
func (e ObjectTrackerEntry) ReplicatedFields() []byte {
	return e.tracked().replicatedFields()
}

// SetReplicatedFields reads what ReplicatedFields returned, once Replication is set.
// It refuses any length but the exact one.
func (e *ObjectTrackerEntry) SetReplicatedFields(data []byte) error {
	t := e.tracked()
	if err := t.setReplicatedFields(data); err != nil {
		return err
	}

	*e = newObjectTrackerEntry(e.ID, t)

	return nil
}
