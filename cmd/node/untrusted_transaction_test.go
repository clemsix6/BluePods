package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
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

	mesh := newFetchTestNode(t)
	if err := mesh.network.Start(); err != nil {
		t.Fatalf("start sender: %v", err)
	}
	peer, err := mesh.network.Connect(producer.network.Addr())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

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

// TestTransactionLimit_AtSubmission checks the exact size at which a client's
// transaction is refused, sent raw or attested, and that the node goes on producing with
// the largest one it takes.
func TestTransactionLimit_AtSubmission(t *testing.T) {
	producer := startProducingNode(t)
	anonymous := client.NewQUICTransport(producer.network.Addr())

	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	attested := func(args int) []byte { return genesis.WrapInATX(rawNoop(key, args)) }
	largest := sort.Search(1<<20, func(args int) bool { return validation.VerifyAttestedTx(attested(args)) != nil }) - 1

	for name, build := range map[string]func(args int) []byte{
		"raw":      func(args int) []byte { return rawNoop(key, args) },
		"attested": attested,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := anonymous.SubmitTx(build(largest)); err != nil {
				t.Errorf("transaction at the limit refused: %v", err)
			}

			if _, err := anonymous.SubmitTx(build(largest + 1)); err == nil {
				t.Error("transaction one byte above the limit accepted")
			}

			awaitProduction(t, producer)
		})
	}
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
