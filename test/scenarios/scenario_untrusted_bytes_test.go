package scenarios

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"math"
	"testing"
	"time"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/network"
	"BluePods/internal/types"
	"BluePods/pkg/client"
	"BluePods/test/harness"
)

const (
	// untrustedScenarioSize keeps a stake quorum when one node is down.
	untrustedScenarioSize = 5

	// untrustedVictim is the node killed once every node has received the hostile
	// bytes: a round that waits for a missing producer is what makes the others go
	// back to the vertices they set aside.
	untrustedVictim = 4

	// strangerRequestTimeout is far above a local round-trip.
	strangerRequestTimeout = 5 * time.Second
)

// TestScenarioUntrustedBytes has a stranger send every node of a running cluster
// bytes that are not what they claim to be: gossip that is no vertex, vertices that
// point outside themselves or expand without end, requests that name nothing or ask
// for everything. The stranger owns a key nobody knows and holds no stake, which is
// all it takes to reach a node. Every node must refuse the bytes, keep running and
// keep agreeing, through the loss and the return of one of them.
func TestScenarioUntrustedBytes(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, untrustedScenarioSize)
	dumpDAGOnFailure(t, c)
	cli := c.Client(0)
	w, coin := fundedWallet(stepCtx(t), t, cli, c.Node(0), 5_000_000)

	sendHostileBytes(t, c)

	for _, n := range c.Alive() {
		_, err := n.WaitEvent(stepCtx(t), "consensus.vertex.rejected", harness.Attr("reason", "malformed"))
		requireNoErr(t, err)
	}

	requireSplitEverywhere(t, c, cli, w, coin)

	c.Kill(untrustedVictim)
	requireSplitEverywhere(t, c, cli, w, coin)

	c.Restart(untrustedVictim)
	requireSplitEverywhere(t, c, cli, w, coin)

	if got := len(c.Alive()); got != untrustedScenarioSize {
		t.Fatalf("%d nodes still running, want %d", got, untrustedScenarioSize)
	}
}

// requireSplitEverywhere commits one split and requires its success on every running
// node.
func requireSplitEverywhere(t *testing.T, c *harness.Cluster, cli *client.Client, w *client.Wallet, coin [32]byte) {
	t.Helper()

	_, hash, err := w.Split(cli, coin, 1_000, client.NewWallet().Pubkey())
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, true, "")
	requireNoErr(t, w.RefreshCoin(cli, coin))
}

// sendHostileBytes connects a stranger to every node and sends each hostile message
// to all of them, then each hostile request. A request may be refused or answered; it
// may not be left hanging.
func sendHostileBytes(t *testing.T, c *harness.Cluster) {
	t.Helper()

	_, key, err := ed25519.GenerateKey(rand.Reader)
	requireNoErr(t, err)

	stranger, err := network.NewNode(network.Config{PrivateKey: key, ListenAddr: "127.0.0.1:0"})
	requireNoErr(t, err)
	t.Cleanup(func() { stranger.Close() })
	requireNoErr(t, stranger.Start())

	for _, n := range c.Alive() {
		peer, err := stranger.Connect(n.QUICAddr)
		requireNoErr(t, err)

		for name, data := range hostileGossip() {
			if err := peer.Send(data); err != nil {
				t.Fatalf("send %q to node %d: %v", name, n.Index, err)
			}
		}

		for name, data := range hostileRequests() {
			ctx, cancel := context.WithTimeout(context.Background(), strangerRequestTimeout)
			_, err := peer.Request(ctx, data)
			hanging := ctx.Err() != nil
			cancel()

			if hanging {
				t.Fatalf("node %d never finished with %q: %v", n.Index, name, err)
			}
		}
	}
}

// hostileGossip returns messages for the one-way stream, where a node expects a
// vertex or a tagged transaction.
func hostileGossip() map[string][]byte {
	garbage := []byte{0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0}

	return map[string][]byte{
		"nothing":                     {},
		"offset outside the message":  garbage,
		"zeros":                       make([]byte, 64),
		"parents outside the message": strangerVertex(0, func(vertex []byte, field, _ uint32) { binary.LittleEndian.PutUint32(vertex[field:], 1<<30) }),
		"billions of parents":         strangerVertex(0, func(vertex []byte, _, vector uint32) { binary.LittleEndian.PutUint32(vertex[vector:], math.MaxInt32) }),
		"parents sharing their bytes": strangerVertex(50_000, nil),
		"broken transaction":          network.EncodeGossipTx(garbage),
	}
}

// hostileRequests returns requests a node must not hang or stop on.
func hostileRequests() map[string][]byte {
	return map[string][]byte{
		"nothing":                    {},
		"offset outside the message": {0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0},
		"every round":                network.EncodeGetVertexRange(&network.GetVertexRangeRequest{To: math.MaxUint64}),
		"rounds nobody has":          network.EncodeGetVertexRange(&network.GetVertexRangeRequest{From: 1 << 63, To: math.MaxUint64}),
		"broken transaction":         network.EncodeSubmitTx(&network.SubmitTxRequest{Body: []byte{0xFF, 0xFF, 0xFF, 0x7F}}),
	}
}

// strangerVertex builds a vertex by a producer nobody knows, whose parent list names
// one and the same link the given number of times. alter, when set, then rewrites the
// message, given where the parents field and the parents vector are stored.
func strangerVertex(parents int, alter func(vertex []byte, field, vector uint32)) []byte {
	const parentsSlot = 12

	random := make([]byte, 128)
	rand.Read(random)

	b := flatbuffers.NewBuilder(1024)
	hash, producer, signature := b.CreateByteVector(random[:32]), b.CreateByteVector(random[32:64]), b.CreateByteVector(random[64:])

	types.VertexLinkStart(b)
	types.VertexLinkAddHash(b, hash)
	types.VertexLinkAddProducer(b, producer)
	link := types.VertexLinkEnd(b)

	types.VertexStartParentsVector(b, parents)
	for i := 0; i < parents; i++ {
		b.PrependUOffsetT(link)
	}
	links := b.EndVector(parents)

	types.VertexStart(b)
	types.VertexAddHash(b, hash)
	types.VertexAddRound(b, 1)
	types.VertexAddProducer(b, producer)
	types.VertexAddSignature(b, signature)
	types.VertexAddParents(b, links)
	b.Finish(types.VertexEnd(b))

	vertex := b.FinishedBytes()
	if alter != nil {
		table := types.GetRootAsVertex(vertex, 0).Table()
		field := uint32(table.Pos) + uint32(table.Offset(parentsSlot))
		alter(vertex, field, field+binary.LittleEndian.Uint32(vertex[field:]))
	}

	return vertex
}
