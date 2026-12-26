package validation

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

// sample is an honest message, with the check that guards it and a way to read it.
type sample struct {
	data   []byte                // data is the message
	verify func([]byte) error    // verify is the check under test
	root   func(data []byte) any // root opens the message as the node does
}

// openVertex, openAttestedTx, openTx, openObject and openSnapshot open a message.
func openVertex(data []byte) any     { return types.GetRootAsVertex(data, 0) }
func openAttestedTx(data []byte) any { return types.GetRootAsAttestedTransaction(data, 0) }
func openTx(data []byte) any         { return types.GetRootAsTransaction(data, 0) }
func openObject(data []byte) any     { return types.GetRootAsObject(data, 0) }
func openSnapshot(data []byte) any   { return types.GetRootAsSnapshot(data, 0) }

// samples returns honest messages of every kind, written by the Go library as this
// repository uses it and by the Rust one. The Rust files hold a vertex with parents
// and attested transactions, a transaction with references and operations, and an
// object, built from the same schemas.
func samples(t *testing.T) map[string]sample {
	t.Helper()

	return map[string]sample{
		"go transaction":          {goTransaction(), VerifyTx, openTx},
		"go attested transaction": {genesis.WrapInATX(goTransaction()), VerifyAttestedTx, openAttestedTx},
		"go object":               {goObject(300), VerifyObject, openObject},
		"go vertex":               {goVertex(3), VerifyVertex, openVertex},
		"go empty vertex":         {goVertex(0), VerifyVertex, openVertex},
		"go snapshot":             {goSnapshot(goObject(40), goVertex(1)), VerifySnapshot, openSnapshot},
		"rust transaction":        {rustMessage(t, "rust_transaction"), VerifyTx, openTx},
		"rust object":             {rustMessage(t, "rust_object"), VerifyObject, openObject},
		"rust vertex":             {rustMessage(t, "rust_vertex"), VerifyVertex, openVertex},
	}
}

// rustMessage reads a message written by the Rust library.
func rustMessage(t *testing.T, name string) []byte {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("testdata", name+".bin"))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}

	return data
}

// goTransaction builds a transaction using every field.
func goTransaction() []byte {
	refs := []genesis.ObjectRefData{{ID: [32]byte{1}, Version: 3}, {Domain: "name.pod"}}
	ops := []genesis.DeclaredOp{
		{Kind: 2, ObjectID: make([]byte, 32), Name: "a.b", TermEpochs: 4},
		{Kind: 0, ObjectID: make([]byte, 32), TargetKind: 1, Target: make([]byte, 32)},
	}

	b := flatbuffers.NewBuilder(1024)
	b.Finish(genesis.BuildTxTableSponsored(b, make([]byte, 32), [32]byte{7}, "transfer", []byte("args"), []uint16{0, 10},
		1000, make([]byte, 32), [32]byte{9}, make([]byte, 64), refs, refs[:1],
		genesis.Sponsorship{FeePayer: make([]byte, 32), ValidUntil: 5}, make([]byte, 64), make([]byte, 64), ops))

	return b.FinishedBytes()
}

// goObject builds an object with the given number of content bytes.
func goObject(size int) []byte {
	b := flatbuffers.NewBuilder(256)
	b.Finish(addObject(b, size))

	return b.FinishedBytes()
}

// addObject writes an object table.
func addObject(b *flatbuffers.Builder, size int) flatbuffers.UOffsetT {
	id, owner, content := b.CreateByteVector(make([]byte, 32)), b.CreateByteVector(make([]byte, 32)), b.CreateByteVector(make([]byte, size))

	types.ObjectStart(b)
	types.ObjectAddId(b, id)
	types.ObjectAddVersion(b, 2)
	types.ObjectAddOwner(b, owner)
	types.ObjectAddReplication(b, 10)
	types.ObjectAddContent(b, content)
	types.ObjectAddFees(b, 8)
	types.ObjectAddParentKind(b, 1)

	return types.ObjectEnd(b)
}

// offsets writes a vector of the given tables.
func offsets(b *flatbuffers.Builder, tables []flatbuffers.UOffsetT) flatbuffers.UOffsetT {
	b.StartVector(4, len(tables), 4)
	for i := len(tables) - 1; i >= 0; i-- {
		b.PrependUOffsetT(tables[i])
	}

	return b.EndVector(len(tables))
}

// addAttestedTx writes an attested transaction carrying the given objects.
func addAttestedTx(b *flatbuffers.Builder, objects ...flatbuffers.UOffsetT) flatbuffers.UOffsetT {
	tx := genesis.BuildTxTableWithRefs(b, make([]byte, 32), [32]byte{1}, "f", nil, nil, 1, nil, [32]byte{2}, make([]byte, 64), nil, nil)

	id, signature, bitmap := b.CreateByteVector(make([]byte, 32)), b.CreateByteVector(make([]byte, 96)), b.CreateByteVector([]byte{3})
	types.QuorumProofStart(b)
	types.QuorumProofAddObjectId(b, id)
	types.QuorumProofAddBlsSignature(b, signature)
	types.QuorumProofAddSignerBitmap(b, bitmap)
	proofs := offsets(b, []flatbuffers.UOffsetT{types.QuorumProofEnd(b)})
	carried := offsets(b, objects)

	types.AttestedTransactionStart(b)
	types.AttestedTransactionAddTransaction(b, tx)
	types.AttestedTransactionAddObjects(b, carried)
	types.AttestedTransactionAddProofs(b, proofs)
	types.AttestedTransactionAddAttestationEpoch(b, 1)

	return types.AttestedTransactionEnd(b)
}

// addLink writes a parent link with the given hash and producer lengths.
func addLink(b *flatbuffers.Builder, hashSize, producerSize int) flatbuffers.UOffsetT {
	hash, producer := b.CreateByteVector(make([]byte, hashSize)), b.CreateByteVector(make([]byte, producerSize))

	types.VertexLinkStart(b)
	types.VertexLinkAddHash(b, hash)
	types.VertexLinkAddProducer(b, producer)

	return types.VertexLinkEnd(b)
}

// goVertex builds a vertex with count parents and count attested transactions.
func goVertex(count int) []byte {
	b := flatbuffers.NewBuilder(1024)

	var links, atxs []flatbuffers.UOffsetT
	for i := 0; i < count; i++ {
		links = append(links, addLink(b, 32, 32))
		atxs = append(atxs, addAttestedTx(b, addObject(b, 10*i)))
	}

	finishVertex(b, 32, links, atxs)

	return b.FinishedBytes()
}

// finishVertex writes the vertex table and closes the message.
func finishVertex(b *flatbuffers.Builder, hashSize int, links, atxs []flatbuffers.UOffsetT) {
	hash, producer := b.CreateByteVector(make([]byte, hashSize)), b.CreateByteVector(make([]byte, 32))
	signature, digest := b.CreateByteVector(make([]byte, 64)), b.CreateByteVector(make([]byte, 32))
	parents, transactions := offsets(b, links), offsets(b, atxs)

	types.FeeSummaryStart(b)
	types.FeeSummaryAddTotalFees(b, 5)
	fees := types.FeeSummaryEnd(b)

	types.VertexStart(b)
	types.VertexAddHash(b, hash)
	types.VertexAddRound(b, 4)
	types.VertexAddProducer(b, producer)
	types.VertexAddSignature(b, signature)
	types.VertexAddParents(b, parents)
	types.VertexAddTransactions(b, transactions)
	types.VertexAddEpoch(b, 1)
	types.VertexAddFeeSummary(b, fees)
	types.VertexAddTimestamp(b, 1)
	types.VertexAddFrontierRound(b, 1)
	types.VertexAddIndexRoot(b, digest)
	types.VertexAddBodyHash(b, digest)
	b.Finish(types.VertexEnd(b))
}

// goSnapshot builds a snapshot carrying one of each entry, with the given bytes as
// its object and its vertex.
func goSnapshot(object, vertex []byte) []byte {
	b := flatbuffers.NewBuilder(1024)
	id := b.CreateByteVector(make([]byte, 32))
	name, signature := b.CreateString("name.pod"), b.CreateByteVector(make([]byte, 96))
	objectData, vertexData := b.CreateByteVector(object), b.CreateByteVector(vertex)

	types.SnapshotObjectStart(b)
	types.SnapshotObjectAddId(b, id)
	types.SnapshotObjectAddData(b, objectData)
	objects := offsets(b, []flatbuffers.UOffsetT{types.SnapshotObjectEnd(b)})

	types.SnapshotVertexStart(b)
	types.SnapshotVertexAddRound(b, 4)
	types.SnapshotVertexAddData(b, vertexData)
	types.SnapshotVertexAddCommitted(b, true)
	vertices := offsets(b, []flatbuffers.UOffsetT{types.SnapshotVertexEnd(b)})

	parent := b.CreateByteVector(make([]byte, 32))
	types.ObjectVersionStart(b)
	types.ObjectVersionAddVersion(b, 1)
	types.ObjectVersionAddParent(b, parent)
	types.ObjectVersionAddChildCount(b, 1)
	versions := offsets(b, []flatbuffers.UOffsetT{types.ObjectVersionEnd(b)})

	types.SnapshotDomainStart(b)
	types.SnapshotDomainAddName(b, name)
	types.SnapshotDomainAddExpiryEpoch(b, 1)
	domains := offsets(b, []flatbuffers.UOffsetT{types.SnapshotDomainEnd(b)})

	types.ObjectSigStart(b)
	types.ObjectSigAddSig(b, signature)
	signatures := offsets(b, []flatbuffers.UOffsetT{types.ObjectSigEnd(b)})

	types.SnapshotStart(b)
	types.SnapshotAddVersion(b, 16)
	types.SnapshotAddObjects(b, objects)
	types.SnapshotAddVertices(b, vertices)
	types.SnapshotAddObjectVersions(b, versions)
	types.SnapshotAddDomains(b, domains)
	types.SnapshotAddSignatures(b, signatures)
	types.SnapshotAddTotalSupply(b, 1)
	b.Finish(types.SnapshotEnd(b))

	return b.FinishedBytes()
}

// readEverything calls every reader a message's generated types offer, at every
// depth, and returns how many bytes of fields they gave out. It goes through the
// methods by reflection, so a field added to a schema is read here without a change.
func readEverything(message any) int {
	value := reflect.ValueOf(message)
	total := 0

	for i := 0; i < value.NumMethod(); i++ {
		name := value.Type().Method(i).Name
		if name == "Init" || name == "Table" || strings.HasPrefix(name, "Mutate") {
			continue
		}

		total += readField(value, name)
	}

	// The two messages carried as bytes inside a snapshot.
	switch m := message.(type) {
	case *types.SnapshotObject:
		total += readEverything(openObject(m.DataBytes()))
	case *types.SnapshotVertex:
		total += readEverything(openVertex(m.DataBytes()))
	}

	return total
}

// readField calls one reader with every argument it accepts.
func readField(value reflect.Value, name string) int {
	method := value.MethodByName(name)
	signature := method.Type()

	switch {
	case signature.NumIn() == 0:
		if data, ok := method.Call(nil)[0].Interface().([]byte); ok {
			return len(data)
		}

		return 8

	case signature.NumIn() == 1 && signature.In(0).Kind() == reflect.Pointer:
		if nested := method.Call([]reflect.Value{reflect.New(signature.In(0).Elem())})[0]; !nested.IsNil() {
			return readEverything(nested.Interface())
		}

		return 0

	case value.MethodByName(name + "Bytes").IsValid():
		return 0 // the same bytes, one at a time
	}

	count, total := int(value.MethodByName(name + "Length").Call(nil)[0].Int()), 0
	for i := 0; i < count; i++ {
		if signature.NumIn() == 1 {
			method.Call([]reflect.Value{reflect.ValueOf(i)})
			total += 8

			continue
		}

		nested := reflect.New(signature.In(0).Elem())
		if method.Call([]reflect.Value{nested, reflect.ValueOf(i)})[0].Bool() {
			total += readEverything(nested.Interface())
		}
	}

	return total
}

// TestVerify_AcceptsHonestMessages checks honest messages pass, whichever library
// wrote them, and that checking them allocates nothing.
func TestVerify_AcceptsHonestMessages(t *testing.T) {
	for name, s := range samples(t) {
		t.Run(name, func(t *testing.T) {
			if err := s.verify(s.data); err != nil {
				t.Fatalf("honest message refused: %v", err)
			}

			readEverything(s.root(s.data))

			if allocs := testing.AllocsPerRun(10, func() { s.verify(s.data) }); allocs > 5 {
				t.Errorf("checking it allocated %v times", allocs)
			}
		})
	}
}

// TestVerify_AcceptedMessagesAreReadable overwrites every position of each message
// with the numbers most likely to lead a reader astray, and cuts it at every length.
// Whatever still passes the check must be readable to the last field, without a panic
// and without giving out many times the bytes it holds.
func TestVerify_AcceptedMessagesAreReadable(t *testing.T) {
	const largestExpansion = 16

	for name, s := range samples(t) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			accepted, refused := 0, 0
			try := func(data []byte) {
				if s.verify(data) != nil {
					refused++
					return
				}

				accepted++
				if got := readEverything(s.root(data)); got > largestExpansion*len(data) {
					t.Fatalf("a message of %d bytes gave out %d", len(data), got)
				}
			}

			for at := range s.data {
				try(s.data[:at:at])
				for _, data := range corrupted(s.data, at) {
					try(data)
				}
			}

			if accepted == 0 || refused == 0 {
				t.Fatalf("%d accepted and %d refused: the corruptions prove nothing", accepted, refused)
			}
		})
	}
}

// TestVerifyAttestedTx_Limit checks the exact size at which a transaction is refused,
// alone and inside a vertex, and that leaving a field out does not change its size.
func TestVerifyAttestedTx_Limit(t *testing.T) {
	build := func(args int, withFee bool) (alone, inVertex []byte) {
		write := func(b *flatbuffers.Builder) flatbuffers.UOffsetT {
			arguments, fee := b.CreateByteVector(make([]byte, args)), b.CreateByteVector(nil)

			types.TransactionStart(b)
			types.TransactionAddArgs(b, arguments)
			if withFee {
				types.TransactionAddFeePayer(b, fee)
			}
			tx := types.TransactionEnd(b)

			types.AttestedTransactionStart(b)
			types.AttestedTransactionAddTransaction(b, tx)

			return types.AttestedTransactionEnd(b)
		}

		b := flatbuffers.NewBuilder(args)
		b.Finish(write(b))
		alone = b.FinishedBytes()

		b = flatbuffers.NewBuilder(args)
		finishVertex(b, 32, nil, []flatbuffers.UOffsetT{write(b)})

		return alone, b.FinishedBytes()
	}

	content := func(data []byte) uint64 {
		v := &verifier{data: data, room: uint64(len(data))}
		root, _ := v.follow(0)
		v.checkTable(root, attestedTxShape)

		return v.content
	}

	for _, withFee := range []bool{false, true} {
		empty, _ := build(0, withFee)
		room := int(maxTransactionContent - content(empty))

		for args, taken := range map[int]bool{room: true, room + 1: false} {
			alone, inVertex := build(args, withFee)

			if err := VerifyAttestedTx(alone); (err == nil) != taken {
				t.Errorf("transaction of %d bytes: %v", content(alone), err)
			}
			if err := VerifyVertex(inVertex); (err == nil) != taken {
				t.Errorf("vertex carrying a transaction of %d bytes: %v", content(alone), err)
			}
		}
	}

	without, _ := build(10, false)
	with, _ := build(10, true)
	if content(without) != content(with) {
		t.Errorf("an empty field left out counts %d, written out %d", content(without), content(with))
	}
}

// corrupted returns copies of data with misleading numbers written at one position.
func corrupted(data []byte, at int) [][]byte {
	size := uint32(len(data))
	words := []uint32{0, 1, 4, size, size - uint32(at), math.MaxInt32, math.MaxInt32 + 1, math.MaxUint32, -uint32(at)}

	var out [][]byte
	for _, word := range words {
		if at+4 <= len(data) {
			altered := bytes.Clone(data)
			binary.LittleEndian.PutUint32(altered[at:], word)
			out = append(out, altered)
		}

		if at+2 <= len(data) {
			altered := bytes.Clone(data)
			binary.LittleEndian.PutUint16(altered[at:], uint16(word))
			out = append(out, altered)
		}
	}

	return out
}

// TestVerify_RefusesHostileMessages checks the shapes an attacker reaches for.
func TestVerify_RefusesHostileMessages(t *testing.T) {
	cases := map[string]struct {
		data   []byte             // data is the hostile message
		verify func([]byte) error // verify is the check it must fail
	}{
		"nothing":                         {nil, VerifyVertex},
		"offset outside the message":      {[]byte{0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0}, VerifyVertex},
		"zeros":                           {make([]byte, 64), VerifyVertex},
		"billions of parents announced":   {announceVector(goVertex(3), 12), VerifyVertex},
		"billions of transactions":        {announceVector(goVertex(3), 14), VerifyVertex},
		"billions of replication factors": {announceVector(goTransaction(), 10), VerifyTx},
		"parents outside the message":     {dangling(goVertex(3), 12), VerifyVertex},
		"objects sharing their bytes":     {overlappingVertex(1000), VerifyVertex},
		"vertex hash of the wrong width":  {vertexWith(31, nil), VerifyVertex},
		"parent without a producer":       {vertexWith(32, []int{32, 0}), VerifyVertex},
		"parent with a short hash":        {vertexWith(32, []int{31, 32}), VerifyVertex},
		"attested without a transaction":  {emptyAttestedTx(), VerifyAttestedTx},
		"field the schema does not have":  {unknownField(), VerifyObject},
		"bytes no field refers to":        {append(goVertex(1), make([]byte, 64<<10)...), VerifyVertex},
		"snapshot with a broken object":   {goSnapshot([]byte{0xFF, 0xFF, 0xFF, 0x7F}, goVertex(1)), VerifySnapshot},
		"snapshot with an empty vertex":   {goSnapshot(goObject(1), nil), VerifySnapshot},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats

			runtime.ReadMemStats(&before)
			err := tc.verify(tc.data)
			runtime.ReadMemStats(&after)

			if err == nil {
				t.Fatal("hostile message accepted")
			}

			if spent := after.TotalAlloc - before.TotalAlloc; spent > 64<<10 {
				t.Fatalf("refusing %d bytes allocated %d", len(tc.data), spent)
			}
		})
	}
}

// fieldAt returns where the field of the given vtable slot is stored in a message.
func fieldAt(data []byte, slot flatbuffers.VOffsetT) flatbuffers.UOffsetT {
	root := flatbuffers.Table{Bytes: data, Pos: flatbuffers.GetUOffsetT(data)}

	return root.Pos + flatbuffers.UOffsetT(root.Offset(slot))
}

// announceVector makes the vector of a root field announce the most elements it can.
func announceVector(data []byte, slot flatbuffers.VOffsetT) []byte {
	at := fieldAt(data, slot)
	binary.LittleEndian.PutUint32(data[at+flatbuffers.GetUOffsetT(data[at:]):], math.MaxUint32)

	return data
}

// dangling makes a root field point outside the message.
func dangling(data []byte, slot flatbuffers.VOffsetT) []byte {
	binary.LittleEndian.PutUint32(data[fieldAt(data, slot):], 1<<30)

	return data
}

// overlappingVertex builds a vertex whose one transaction carries the same object
// count times: rebuilt, each reference is written in full.
func overlappingVertex(count int) []byte {
	b := flatbuffers.NewBuilder(1024)
	object := addObject(b, 32<<10)

	objects := make([]flatbuffers.UOffsetT, count)
	for i := range objects {
		objects[i] = object
	}

	finishVertex(b, 32, nil, []flatbuffers.UOffsetT{addAttestedTx(b, objects...)})

	return b.FinishedBytes()
}

// vertexWith builds a vertex with a hash of the given width and, when link is given,
// one parent whose hash and producer have those widths.
func vertexWith(hashSize int, link []int) []byte {
	b := flatbuffers.NewBuilder(256)

	var links []flatbuffers.UOffsetT
	if link != nil {
		links = append(links, addLink(b, link[0], link[1]))
	}

	finishVertex(b, hashSize, links, nil)

	return b.FinishedBytes()
}

// emptyAttestedTx builds an attested transaction with no transaction in it.
func emptyAttestedTx() []byte {
	b := flatbuffers.NewBuilder(64)
	types.AttestedTransactionStart(b)
	types.AttestedTransactionAddAttestationEpoch(b, 1)
	b.Finish(types.AttestedTransactionEnd(b))

	return b.FinishedBytes()
}

// unknownField builds an object with one more field than the schema has.
func unknownField() []byte {
	b := flatbuffers.NewBuilder(64)
	b.StartObject(len(objectShape.fields) + 1)
	b.PrependUint64Slot(len(objectShape.fields), 1, 0)
	b.Finish(b.EndObject())

	return b.FinishedBytes()
}
