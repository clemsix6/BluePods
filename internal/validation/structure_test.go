package validation

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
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
	name := b.CreateString("name.pod")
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

	types.SnapshotStart(b)
	types.SnapshotAddVersion(b, 16)
	types.SnapshotAddObjects(b, objects)
	types.SnapshotAddVertices(b, vertices)
	types.SnapshotAddObjectVersions(b, versions)
	types.SnapshotAddDomains(b, domains)
	types.SnapshotAddTotalSupply(b, 1)
	b.Finish(types.SnapshotEnd(b))

	return b.FinishedBytes()
}

// fieldReader is one method of a generated type that reads a field.
type fieldReader struct {
	method int          // method is the index of the method among those of the type
	length int          // length is the index of the method giving the number of elements, -1 when the field is not a vector
	nested reflect.Type // nested is the table the method fills, nil when it returns the value itself
}

// fieldReaders keeps the readers of each generated type: finding them costs far more than
// calling them.
var fieldReaders sync.Map

// readersOf returns the methods of a generated type that read a field. It finds them by
// reflection, so a field added to a schema is read here without a change.
func readersOf(message reflect.Type) []fieldReader {
	if known, ok := fieldReaders.Load(message); ok {
		return known.([]fieldReader)
	}

	var readers []fieldReader
	for i := range message.NumMethod() {
		method := message.Method(i)
		if method.Name == "Init" || method.Name == "Table" || strings.HasPrefix(method.Name, "Mutate") {
			continue
		}
		if method.Name == "UnPackTo" {
			continue // what UnPack does, into a copy the caller gives
		}
		if _, whole := message.MethodByName(method.Name + "Bytes"); whole {
			continue // the same bytes, one at a time
		}

		// The receiver is the first argument, a table to fill or an index follow.
		reader := fieldReader{method: i, length: -1}
		if method.Type.NumIn() > 1 && method.Type.In(1).Kind() == reflect.Pointer {
			reader.nested = method.Type.In(1).Elem()
		}
		if last := method.Type.In(method.Type.NumIn() - 1); last.Kind() == reflect.Int {
			length, _ := message.MethodByName(method.Name + "Length")
			reader.length = length.Index
		}

		readers = append(readers, reader)
	}

	fieldReaders.Store(message, readers)

	return readers
}

// readEverything calls every reader a message's generated types offer, at every
// depth, and returns how many bytes of fields they gave out.
func readEverything(message any) int {
	value := reflect.ValueOf(message)
	total := 0

	for _, reader := range readersOf(value.Type()) {
		total += reader.read(value)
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

// read reads the field of a message, every element of it for a vector, and returns how
// many bytes it gave out.
func (r fieldReader) read(message reflect.Value) int {
	if r.length < 0 {
		return r.readOne(message)
	}

	count, total := int(message.Method(r.length).Call(nil)[0].Int()), 0
	for i := range count {
		total += r.readOne(message, reflect.ValueOf(i))
	}

	return total
}

// readOne calls the reader once, with the index of the element for a vector.
func (r fieldReader) readOne(message reflect.Value, index ...reflect.Value) int {
	if r.nested == nil {
		if data, ok := message.Method(r.method).Call(index)[0].Interface().([]byte); ok {
			return len(data)
		}

		return 8
	}

	table := reflect.New(r.nested)
	found := message.Method(r.method).Call(append([]reflect.Value{table}, index...))[0]
	if found.IsZero() {
		return 0
	}

	return readEverything(table.Interface())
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
//
// The numbers are written out rather than taken from the code: a node that refuses what
// the others take leaves their chain, so changing one is changing the protocol.
func TestVerifyAttestedTx_Limit(t *testing.T) {
	const (
		// limit is the largest content of a transaction.
		limit = 1 << 20

		// emptyContent is the content of a transaction with nothing in it: four bytes for
		// each of its two tables, those of every number, and for every list its place and
		// its length, four bytes each.
		emptyContent = 2*4 + (4 + 2*8 + 8) + (10*8 + 4*8 + 2 + 8 + 8)
	)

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
		const room = limit - emptyContent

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

// TestVerify_Padding checks how much larger than its fields a message may be.
func TestVerify_Padding(t *testing.T) {
	object := goObject(5000)

	v := &verifier{data: object, room: uint64(len(object))}
	root, _ := v.follow(0)
	if err := v.checkTable(root, objectShape); err != nil {
		t.Fatalf("object refused: %v", err)
	}

	largest := 2*(len(object)-int(v.room)) + 1024
	padded := append(bytes.Clone(object), make([]byte, largest+1-len(object))...)

	if err := VerifyObject(padded[:largest]); err != nil {
		t.Errorf("object padded to %d bytes: %v", largest, err)
	}
	if VerifyObject(padded) == nil {
		t.Errorf("object padded to %d bytes accepted", largest+1)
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
		"transactions sharing bytes":      {repeatedInVertex(1000, false, addWholeTx), VerifyVertex},
		"small transactions sharing":      {repeatedInVertex(5000, false, addBareTx), VerifyVertex},
		"parents sharing their bytes":     {repeatedInVertex(5000, true, addWholeLink), VerifyVertex},
		"field cut by the end":            {cutField(), VerifyObject},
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

// addWholeTx writes an attested transaction carrying a large object.
func addWholeTx(b *flatbuffers.Builder) flatbuffers.UOffsetT {
	return addAttestedTx(b, addObject(b, 32<<10))
}

// addBareTx writes an attested transaction with nothing in it.
func addBareTx(b *flatbuffers.Builder) flatbuffers.UOffsetT {
	types.TransactionStart(b)
	tx := types.TransactionEnd(b)
	types.AttestedTransactionStart(b)
	types.AttestedTransactionAddTransaction(b, tx)

	return types.AttestedTransactionEnd(b)
}

// addWholeLink writes a parent link.
func addWholeLink(b *flatbuffers.Builder) flatbuffers.UOffsetT { return addLink(b, 32, 32) }

// repeatedInVertex builds a vertex listing one entry count times, as parents or as
// transactions: the entry is in the message once, and rebuilt every time it is listed.
func repeatedInVertex(count int, parents bool, add func(*flatbuffers.Builder) flatbuffers.UOffsetT) []byte {
	b := flatbuffers.NewBuilder(1024)
	listed := slices.Repeat([]flatbuffers.UOffsetT{add(b)}, count)

	if parents {
		finishVertex(b, 32, listed, nil)
	} else {
		finishVertex(b, 32, nil, listed)
	}

	return b.FinishedBytes()
}

// cutField writes by hand an object whose one field starts four bytes before the end of
// the message and is eight bytes wide.
func cutField() []byte {
	return []byte{
		12, 0, 0, 0, // the root table is at 12
		8, 0, 8, 0, 0, 0, 4, 0, // its vtable, at 4: no first field, the second one 4 bytes in
		8, 0, 0, 0, // the table: its vtable is 8 bytes before
		1, 2, 3, 4, // half of the version
	}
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
