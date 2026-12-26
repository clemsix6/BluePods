package consensus

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"BluePods/internal/network"
	"BluePods/internal/types"
)

// newSigner returns a node that only signs vertices for a validator, so a test can give it
// content no honest node would.
func newSigner(t *testing.T, v testValidator) *DAG {
	t.Helper()

	return &DAG{store: newStore(newTestStorage(t)), privKey: v.privKey, pubKey: v.pubKey}
}

// signVertexWith signs a vertex that carries the given transactions.
func (d *DAG) signVertexWith(round uint64, parents []Hash, txs ...[]byte) builtVertex {
	data := d.buildVertex(round, parents, txs)

	return builtVertex{data: data, hash: vertexHashOf(data), producer: d.pubKey}
}

// signVertexOfSize signs a round-zero vertex as large as it can be without exceeding size.
func signVertexOfSize(t *testing.T, v testValidator, size int) builtVertex {
	t.Helper()

	const alignment = 16
	signer := newSigner(t, v)
	padded := func(padding int) builtVertex {
		return signer.signVertexWith(0, nil, buildTestATX(t, strings.Repeat("x", padding), nil, nil, 0))
	}

	envelope := len(padded(size/2).data) - size/2
	vertex := padded(size - envelope - alignment)
	if len(vertex.data) > size || len(vertex.data) < size-3*alignment {
		t.Fatalf("built a vertex of %d bytes for a size of %d", len(vertex.data), size)
	}

	return vertex
}

// TestVertexLimits_RefusedForGood delivers vertices no node may store. None is stored, and
// none waits: whatever the receiver learns later, its verdict cannot change.
func TestVertexLimits_RefusedForGood(t *testing.T) {
	members, _ := newTestValidatorSet(4)
	invented := parentLink{hash: Hash{0xFA, 0xCE}, producer: members[1].pubKey}

	for name, c := range map[string]struct {
		build  func(t *testing.T, v testValidator) builtVertex // build signs the vertex
		reason string                                          // reason is the expected rejection reason
	}{
		"round zero names a parent": {func(t *testing.T, v testValidator) builtVertex {
			return buildVertexOver(t, v, 0, []parentLink{invented})
		}, "parent_round"},
		"no parent above round zero": {func(t *testing.T, v testValidator) builtVertex {
			return buildVertexOver(t, v, 1, nil)
		}, "parent_round"},
		"one parent named twice": {func(t *testing.T, v testValidator) builtVertex {
			return buildVertexOver(t, v, 1, []parentLink{invented, {hash: Hash{1}}, invented})
		}, "repeated_parent"},
		"too large": {func(t *testing.T, v testValidator) builtVertex {
			return signVertexOfSize(t, v, maxVertexBytes+64)
		}, "too_large"},
	} {
		for sender, v := range map[string]testValidator{"validator": members[2], "stranger": newTestValidator()} {
			t.Run(name+" from a "+sender, func(t *testing.T) {
				node := newIngressNode(t, members)
				vertex := c.build(t, v)
				vertex.deliverTo(node)

				if node.store.has(vertex.hash) {
					t.Error("the vertex was stored")
				}
				if pendingHashes(node.DAG)[vertex.hash] {
					t.Error("the vertex was set aside")
				}

				err := node.validateVertex(types.GetRootAsVertex(vertex.data, 0), vertex.data)
				if reason := classifyRejection(err); reason != c.reason {
					t.Errorf("refused with %q (%v), want %q", reason, err, c.reason)
				}
			})
		}
	}
}

// TestVertexLimits_LargestVertexIsStored delivers a vertex just within the size limit.
func TestVertexLimits_LargestVertexIsStored(t *testing.T) {
	members, _ := newTestValidatorSet(4)
	node := newIngressNode(t, members)

	vertex := signVertexOfSize(t, members[1], maxVertexBytes)
	vertex.deliverTo(node)

	if !node.store.has(vertex.hash) {
		t.Errorf("a vertex of %d bytes was refused, the limit is %d", len(vertex.data), maxVertexBytes)
	}
}

// TestVertexLimits_LargestVertexIsServed asks a peer, over a real connection, for as many
// bytes as a vertex may weigh. A stored vertex no peer could serve would hold back every
// node that missed it, and everything built on it.
func TestVertexLimits_LargestVertexIsServed(t *testing.T) {
	members, _ := newTestValidatorSet(2)
	largest := bytes.Repeat([]byte{1}, maxVertexBytes)

	server, client := startNetworkNode(t, members[0]), startNetworkNode(t, members[1])
	server.OnRequest(func(*network.Peer, []byte) ([]byte, error) {
		return network.EncodeGetVertexResp(&network.GetVertexResponse{Found: true, Data: largest}), nil
	})
	peer, err := client.Connect(server.Addr())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	answer, err := peer.Request(ctx, network.EncodeGetVertex(&network.GetVertexRequest{}))
	if err != nil {
		t.Fatalf("a vertex of %d bytes could not be fetched: %v", len(largest), err)
	}
	if resp, err := network.DecodeGetVertexResp(answer); err != nil || !bytes.Equal(resp.Data, largest) {
		t.Errorf("the vertex came back altered (%v)", err)
	}
}

// startNetworkNode starts a network node on a local port.
func startNetworkNode(t *testing.T, v testValidator) *network.Node {
	t.Helper()

	node, err := network.NewNode(network.Config{PrivateKey: v.privKey, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("network node: %v", err)
	}
	t.Cleanup(func() { node.Close() })
	if err := node.Start(); err != nil {
		t.Fatalf("start the network node: %v", err)
	}

	return node
}

// TestVertexLimits_InventedParentUnderRoundZero has one validator sign a round-zero vertex
// over a parent that does not exist, at the start of the chain or later under a private
// chain that reaches the frontier. Every round must be decided all the same.
func TestVertexLimits_InventedParentUnderRoundZero(t *testing.T) {
	const last = 2*anchorSilenceSpanRounds + 10

	for name, attack := range map[string]uint64{"at the start": 0, "long after": 40} {
		t.Run(name, func(t *testing.T) {
			vals, _ := newTestValidatorSet(4)
			a, b := newIngressNode(t, vals), newIngressNode(t, vals)
			rootless := buildVertexOver(t, vals[3], 0, []parentLink{{hash: Hash{0xFA, 0xCE}, producer: vals[0].pubKey}})

			for r := range uint64(last + 1) {
				var parents []parentLink
				if r > 0 {
					parents = storedLinks(a.DAG, r-1)
				}
				for _, v := range vals {
					buildVertexOver(t, v, r, parents).deliverTo(a, b)
				}
				if r == attack {
					releaseChain(t, vals[3], rootless, attack, a, b)
				}
				a.decide()
				b.decide()
			}

			requireSameDecisions(t, a, b, 0, last-5)
		})
	}
}

// releaseChain delivers a private chain of one validator, from its root up to the round.
func releaseChain(t *testing.T, v testValidator, root builtVertex, to uint64, nodes ...*ingressNode) {
	t.Helper()

	root.deliverTo(nodes...)
	for r := uint64(1); r <= to; r++ {
		root = buildVertexOver(t, v, r, []parentLink{root.link()})
		root.deliverTo(nodes...)
	}
}

// TestPendingRetry_AbsentParentCostsOneLookup leaves a vertex waiting for a parent that
// does not exist, above many stored ones. A pass over the buffer must not check those
// again: one validator could otherwise make each honest arrival arbitrarily slow.
func TestPendingRetry_AbsentParentCostsOneLookup(t *testing.T) {
	const width = 500

	vals, _ := newTestValidatorSet(4)
	node := newIngressNode(t, vals)
	signer := newSigner(t, vals[3])

	var links []parentLink
	for i := range width {
		vertex := signer.signVertexWith(0, nil, buildTestATX(t, fmt.Sprintf("vertex_%d", i), nil, nil, 0))
		vertex.deliverTo(node)
		links = append(links, vertex.link())
	}

	late := signer.signVertexWith(0, nil, buildTestATX(t, "late", nil, nil, 0))
	waiting := buildVertexOver(t, vals[3], 1, append(links, late.link()))
	waiting.deliverTo(node)
	node.processPendingVertices()

	if allocs := testing.AllocsPerRun(20, func() { node.processPendingVertices() }); allocs > width/2 {
		t.Errorf("a pass over one waiting vertex of %d parents made %.0f allocations", width+1, allocs)
	}

	late.deliverTo(node)
	if !node.store.has(waiting.hash) {
		t.Error("the vertex was not stored once its last parent arrived")
	}
}

// TestValidateParents_ReadsNoParentBody checks a vertex above a heavy parent. The check
// needs the round of the parent alone, and a vertex names thousands of them.
func TestValidateParents_ReadsNoParentBody(t *testing.T) {
	const weight = 4 << 20

	vals, _ := newTestValidatorSet(4)
	node := newIngressNode(t, vals)
	heavy := signVertexOfSize(t, vals[1], weight)
	heavy.deliverTo(node)
	child := types.GetRootAsVertex(buildVertexOver(t, vals[2], 1, []parentLink{heavy.link()}).data, 0)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	err := node.validateParents(child, 0)
	runtime.ReadMemStats(&after)

	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	if read := after.TotalAlloc - before.TotalAlloc; read > weight/2 {
		t.Errorf("checking one link allocated %d bytes, the parent weighs %d", read, weight)
	}
}
