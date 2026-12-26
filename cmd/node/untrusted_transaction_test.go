package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"math"
	"sort"
	"testing"
	"time"

	flatbuffers "github.com/google/flatbuffers/go"
	"github.com/zeebo/blake3"

	"BluePods/internal/genesis"
	"BluePods/internal/network"
	"BluePods/internal/types"
	"BluePods/internal/validation"
	"BluePods/pkg/client"
)

// startProducingNode starts a node that produces alone, through its real construction
// path, and serves over the network.
func startProducingNode(t *testing.T) *Node {
	t.Helper()

	n := newFetchTestNode(t)
	n.cfg.Bootstrap, n.cfg.MinValidators = true, 1

	if err := n.initConsensus(); err != nil {
		t.Fatalf("start consensus: %v", err)
	}
	t.Cleanup(func() { n.dag.Close() })

	n.setupMessageHandlers()
	n.setupRequestHandlers()
	if err := n.network.Start(); err != nil {
		t.Fatalf("start network: %v", err)
	}

	return n
}

// awaitProduction fails the test unless the node goes on producing.
func awaitProduction(t *testing.T, n *Node) {
	t.Helper()

	const rounds = 3

	target := n.dag.Round() + rounds
	for deadline := time.Now().Add(20 * time.Second); n.dag.Round() < target; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("node stopped producing at round %d", n.dag.Round())
		}
	}
}

// TestMalformedTransaction_LeavesTheNodeProducing sends a producing node transactions
// that are broken where only the building of a vertex reads them, from a client nobody
// knows and as gossip from a node of the mesh. Building runs on a goroutine of the node,
// where a panic would end the whole process.
func TestMalformedTransaction_LeavesTheNodeProducing(t *testing.T) {
	producer := startProducingNode(t)
	anonymous := client.NewQUICTransport(producer.network.Addr())

	peer := connectMesh(t, producer)

	for name, body := range map[string][]byte{
		"gas coin longer than the message":   gasCoinPastTheEnd(t),
		"object version outside the message": objectVersionOutside(t),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := anonymous.SubmitTx(body); err == nil {
				t.Error("malformed transaction accepted from a client")
			}

			if err := peer.Send(network.EncodeGossipTx(body)); err != nil {
				t.Fatalf("gossip: %v", err)
			}

			awaitProduction(t, producer)
		})
	}

	sound, _ := attestedNoop(t)
	if _, err := anonymous.SubmitTx(sound); err != nil {
		t.Fatalf("sound transaction refused: %v", err)
	}
	awaitProduction(t, producer)
}

// connectMesh starts another node and returns its connection to the given one.
func connectMesh(t *testing.T, n *Node) *network.Peer {
	t.Helper()

	other := newFetchTestNode(t)
	if err := other.network.Start(); err != nil {
		t.Fatalf("start sender: %v", err)
	}

	peer, err := other.network.Connect(n.network.Addr())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	return peer
}

// carries reports whether a vertex of a node that produces alone holds a transaction. It
// fails the test if another node would refuse one of its vertices.
func carries(t *testing.T, n *Node, hash [32]byte) (found bool) {
	t.Helper()

	for _, data := range n.dag.VertexRange(0, n.dag.Round(), math.MaxInt) {
		if err := validation.VerifyVertex(data); err != nil {
			t.Fatalf("the node made a vertex others refuse: %v", err)
		}

		vertex := types.GetRootAsVertex(data, 0)
		for i := range vertex.TransactionsLength() {
			var atx types.AttestedTransaction
			vertex.Transactions(&atx, i)
			found = found || bytes.Equal(atx.Transaction(nil).HashBytes(), hash[:])
		}
	}

	return found
}

// TestTransactionLimit_AtEveryEntry checks the exact size at which a transaction is refused,
// by each way into the vertices of a node: a client sends it raw or attested, or the mesh
// gossips it. One transaction too large would cost the node the whole vertex.
func TestTransactionLimit_AtEveryEntry(t *testing.T) {
	producer := startProducingNode(t)
	anonymous := client.NewQUICTransport(producer.network.Addr())
	peer := connectMesh(t, producer)

	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	largest := sort.Search(1<<20, func(args int) bool {
		return validation.VerifyAttestedTx(genesis.WrapInATX(rawNoop(key, args))) != nil
	}) - 1

	// The arguments of each entry differ in size, so that no two share a transaction.
	for name, entry := range map[string]struct {
		below  int                          // below is how far under the limit its transaction is
		submit func(raw []byte) (err error) // submit sends the transaction
	}{
		"raw":      {0, func(raw []byte) error { _, err := anonymous.SubmitTx(raw); return err }},
		"attested": {1, func(raw []byte) error { _, err := anonymous.SubmitTx(genesis.WrapInATX(raw)); return err }},
		"gossip":   {2, func(raw []byte) error { return peer.Send(network.EncodeGossipTx(genesis.WrapInATX(raw))) }},
	} {
		t.Run(name, func(t *testing.T) {
			tooLarge, fits := rawNoop(key, largest+1+entry.below), rawNoop(key, largest-entry.below)

			if err := entry.submit(tooLarge); err == nil && name != "gossip" {
				t.Error("the sender of a transaction above the limit is not told")
			}
			if err := entry.submit(fits); err != nil {
				t.Fatalf("transaction within the limit refused: %v", err)
			}

			awaitNodeState(t, "the transaction is in a vertex", func() bool { return carries(t, producer, rawHash(fits)) })
			awaitProduction(t, producer)
			if carries(t, producer, rawHash(tooLarge)) {
				t.Error("a transaction above the limit is in a vertex")
			}
		})
	}
}

// TestFaucet_TransactionReachesAVertex checks the transaction a node builds itself passes
// the check every other goes through.
func TestFaucet_TransactionReachesAVertex(t *testing.T) {
	producer := startProducingNode(t)

	_, hash, err := client.NewQUICTransport(producer.network.Addr()).Faucet([32]byte{1}, 1)
	if err != nil {
		t.Fatalf("faucet: %v", err)
	}
	awaitNodeState(t, "the faucet transaction is in a vertex", func() bool { return carries(t, producer, hash) })
}

// awaitNodeState waits for a node to reach a state.
func awaitNodeState(t *testing.T, what string, reached func() bool) {
	t.Helper()

	for deadline := time.Now().Add(20 * time.Second); !reached(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never happened: %s", what)
		}
	}
}

// rawHash returns the hash a raw transaction declares.
func rawHash(raw []byte) [32]byte {
	return [32]byte(types.GetRootAsTransaction(raw, 0).HashBytes())
}

// rawNoop builds a signed raw transaction whose arguments have the given size.
func rawNoop(key ed25519.PrivateKey, args int) []byte {
	sender, pod, arguments := key.Public().(ed25519.PublicKey), [32]byte{1}, make([]byte, args)

	hash := blake3.Sum256(genesis.BuildUnsignedTxBytes(sender, pod, "noop", arguments, nil, 1000, nil))
	signature := ed25519.Sign(key, hash[:])

	builder := flatbuffers.NewBuilder(args + 1024)
	builder.Finish(genesis.BuildTxTable(builder, sender, pod, "noop", arguments, nil, 1000, nil, hash, signature))

	return builder.FinishedBytes()
}

// attestedNoop builds an attested transaction naming a recognizable gas coin.
func attestedNoop(t *testing.T) (body, gasCoin []byte) {
	t.Helper()

	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	gasCoin = bytes.Repeat([]byte{0xC7}, 32)

	return genesis.BuildAttestedTx(key, [32]byte{1}, "noop", nil, nil, 1000, gasCoin), gasCoin
}

// gasCoinPastTheEnd builds a transaction whose gas coin claims more bytes than the
// message holds.
func gasCoinPastTheEnd(t *testing.T) []byte {
	t.Helper()

	body, gasCoin := attestedNoop(t)

	at := bytes.Index(body, gasCoin)
	if at < flatbuffers.SizeUOffsetT {
		t.Fatal("gas coin not found in the transaction")
	}
	binary.LittleEndian.PutUint32(body[at-flatbuffers.SizeUOffsetT:], 1<<30)

	return body
}

// objectVersionOutside builds a transaction whose one object places its version past the
// end of the message.
func objectVersionOutside(t *testing.T) []byte {
	t.Helper()

	b := flatbuffers.NewBuilder(512)

	hash := b.CreateByteVector(bytes.Repeat([]byte{1}, 32))
	types.TransactionStart(b)
	types.TransactionAddHash(b, hash)
	tx := types.TransactionEnd(b)

	types.ObjectStart(b)
	types.ObjectAddVersion(b, 7)
	types.ObjectAddFees(b, 9)
	object := types.ObjectEnd(b)

	types.AttestedTransactionStartObjectsVector(b, 1)
	b.PrependUOffsetT(object)
	objects := b.EndVector(1)

	types.AttestedTransactionStart(b)
	types.AttestedTransactionAddTransaction(b, tx)
	types.AttestedTransactionAddObjects(b, objects)
	b.Finish(types.AttestedTransactionEnd(b))
	body := b.FinishedBytes()

	var obj types.Object
	types.GetRootAsAttestedTransaction(body, 0).Objects(&obj, 0)

	const versionSlot = 6
	table := obj.Table()
	vtable := int(table.Pos) - int(table.GetSOffsetT(table.Pos))
	binary.LittleEndian.PutUint16(body[vtable+versionSlot:], 0xFFFF)

	return body
}
