package attest

import (
	"bytes"
	"os"
	"regexp"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"
	"github.com/zeebo/blake3"

	"BluePods/internal/types"
)

// TestContentHash_CoversKindAndContent checks the hash changes with the kind and with the
// content, and covers one byte of kind followed by the content, as other clients read it.
func TestContentHash_CoversKindAndContent(t *testing.T) {
	content := []byte("content")
	want := blake3.Sum256(append([]byte{byte(types.ObjectKindCoin)}, content...))

	if got := ContentHash(types.ObjectKindCoin, content); got != want {
		t.Errorf("got %x, want %x", got, want)
	}
	if ContentHash(types.ObjectKindObject, content) == want {
		t.Error("the kind is left out")
	}
	if ContentHash(types.ObjectKindCoin, []byte("Content")) == want {
		t.Error("the content is left out")
	}
	if string(content) != "content" {
		t.Error("the content was written over")
	}
}

// hashedObject holds one value per field of the Object schema.
type hashedObject struct {
	id, owner, content []byte           // id, owner and content are the variable-length fields
	version, fees      uint64           // version and fees are the wide integers
	replication        uint16           // replication is the holder count
	parentKind         byte             // parentKind says what owner names
	kind               types.ObjectKind // kind says what the object is
}

// hash builds the object and returns its attestation hash.
func (o hashedObject) hash() [32]byte {
	builder := flatbuffers.NewBuilder(256)
	idVec := builder.CreateByteVector(o.id)
	ownerVec := builder.CreateByteVector(o.owner)
	contentVec := builder.CreateByteVector(o.content)

	types.ObjectStart(builder)
	types.ObjectAddId(builder, idVec)
	types.ObjectAddVersion(builder, o.version)
	types.ObjectAddOwner(builder, ownerVec)
	types.ObjectAddReplication(builder, o.replication)
	types.ObjectAddContent(builder, contentVec)
	types.ObjectAddFees(builder, o.fees)
	types.ObjectAddParentKind(builder, o.parentKind)
	types.ObjectAddKind(builder, o.kind)
	builder.Finish(types.ObjectEnd(builder))

	return ComputeObjectHash(types.GetRootAsObject(builder.FinishedBytes(), 0))
}

// TestComputeObjectHash_CoversEveryField checks the hash is stable and changes
// with every field the schema declares, so a proof never outlives a rewrite of the
// object. A field added to the schema without a case here fails the test.
func TestComputeObjectHash_CoversEveryField(t *testing.T) {
	base := hashedObject{
		id: bytes.Repeat([]byte{1}, 32), owner: bytes.Repeat([]byte{2}, 32), content: []byte("content"),
		version: 42, fees: 7, replication: 10,
	}

	if base.hash() != base.hash() {
		t.Fatal("the hash of one object is not stable")
	}

	mutations := map[string]func(*hashedObject){
		"id":          func(o *hashedObject) { o.id = bytes.Repeat([]byte{9}, 32) },
		"version":     func(o *hashedObject) { o.version++ },
		"owner":       func(o *hashedObject) { o.owner = bytes.Repeat([]byte{9}, 32) },
		"replication": func(o *hashedObject) { o.replication++ },
		"content":     func(o *hashedObject) { o.content = []byte("other") },
		"fees":        func(o *hashedObject) { o.fees++ },
		"parent_kind": func(o *hashedObject) { o.parentKind++ },
		"kind":        func(o *hashedObject) { o.kind++ },
	}

	schema, err := os.ReadFile("../../types/object.fbs")
	if err != nil {
		t.Fatalf("read the schema: %v", err)
	}

	for _, field := range regexp.MustCompile(`(?m)^\s+([a-z_]+)\s*:`).FindAllSubmatch(schema, -1) {
		mutate, ok := mutations[string(field[1])]
		if !ok {
			t.Errorf("%s: no case, make sure the hash covers it", field[1])
			continue
		}

		changed := base
		mutate(&changed)
		if changed.hash() == base.hash() {
			t.Errorf("%s: a rewritten object keeps the hash of the original", field[1])
		}
	}

	// The same bytes, split differently between two fields.
	shifted := base
	shifted.owner, shifted.content = append(bytes.Clone(base.owner), 'c'), []byte("ontent")
	if shifted.hash() == base.hash() {
		t.Error("moving a byte from one field to the next keeps the hash")
	}
}
