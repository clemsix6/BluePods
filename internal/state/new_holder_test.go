package state

import (
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/genesis"
	"BluePods/internal/podvm"
	"BluePods/internal/types"
)

// attachedVersion is the version of the object the transactions below carry.
const attachedVersion = 5

// txOver builds a transaction of rulesOwner that names one object as mutable and calls a
// pod no node has.
func txOver(id Hash) *types.Transaction {
	return types.GetRootAsTransaction(genesis.BuildUnsignedTxBytesSponsored(rulesOwner[:], rulesPod, "f", nil, nil, 0,
		gasCoinID[:], []genesis.ObjectRefData{{ID: id, Version: attachedVersion}}, nil, genesis.Terms{}, nil, nil), 0)
}

// carrying wraps a transaction with a copy of one object.
func carrying(tx *types.Transaction, obj *types.ObjectT) []byte {
	builder := flatbuffers.NewBuilder(1024)
	txOffset := genesis.RebuildTxInBuilder(builder, tx)
	objOffset := obj.Pack(builder)

	types.AttestedTransactionStartObjectsVector(builder, 1)
	builder.PrependUOffsetT(objOffset)
	objects := builder.EndVector(1)

	types.AttestedTransactionStart(builder)
	types.AttestedTransactionAddTransaction(builder, txOffset)
	types.AttestedTransactionAddObjects(builder, objects)
	builder.Finish(types.AttestedTransactionEnd(builder))

	return builder.FinishedBytes()
}

// TestExecute_FailureLeavesEveryHolderACopy checks a transaction whose pod fails leaves
// each holder with the object at its next version, content unchanged, whatever that node
// had: one that has just become a holder has nothing yet, or an old copy.
func TestExecute_FailureLeavesEveryHolderACopy(t *testing.T) {
	id := Hash{0x51}
	at := func(version uint64, content string) *types.ObjectT {
		return changed(plainObject(id, 10, content), func(o *types.ObjectT) { o.Version = version })
	}

	for name, tc := range map[string]struct {
		holder  bool           // holder is whether the node holds the object
		stored  *types.ObjectT // stored is its copy beforehand, nil for none
		version uint64         // version is the version of its copy afterwards, zero for none
		content string         // content is the content of its copy afterwards
	}{
		"holder with the current copy": {true, at(attachedVersion, "true"), attachedVersion + 1, "true"},
		"holder without a copy":        {true, nil, attachedVersion + 1, "true"},
		"holder with an old copy":      {true, at(attachedVersion-2, "old"), attachedVersion + 1, "true"},
		"holder with a newer copy":     {true, at(attachedVersion+2, "newer"), attachedVersion + 2, "newer"},
		"other node":                   {false, nil, 0, ""},
		"former holder, behind":        {false, at(attachedVersion-2, "old"), attachedVersion - 2, "old"},
	} {
		t.Run(name, func(t *testing.T) {
			s := New(newTestStorage(t), podvm.New())
			s.SetIsHolder(func([32]byte, uint16) bool { return tc.holder })
			if tc.stored != nil {
				s.SetObject(tc.stored.Encode())
			}

			if err := s.Execute(carrying(txOver(id), at(attachedVersion, "true"))); err == nil {
				t.Fatal("the pod does not exist, yet its call succeeded")
			}

			data := s.GetObject(id)
			if (data != nil) != (tc.version > 0) {
				t.Fatalf("has a copy = %v, want %v", data != nil, tc.version > 0)
			}
			if data == nil {
				return
			}

			obj := types.GetRootAsObject(data, 0)
			if obj.Version() != tc.version || string(obj.ContentBytes()) != tc.content {
				t.Fatalf("copy %q at version %d, want %q at version %d", obj.ContentBytes(), obj.Version(), tc.content, tc.version)
			}
		})
	}
}
