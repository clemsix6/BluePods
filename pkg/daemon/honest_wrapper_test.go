package daemon

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"testing"
	"time"

	flatbuffers "github.com/google/flatbuffers/go"
	"github.com/zeebo/blake3"

	"BluePods/internal/aggregation"
	"BluePods/internal/attest"
	"BluePods/internal/consensus"
	"BluePods/internal/genesis"
	"BluePods/internal/network"
	"BluePods/internal/types"
	"BluePods/internal/validation"
	"BluePods/internal/validators"
)

// testCluster is a set of mock nodes that store and attest the same objects.
type testCluster struct {
	nodes     []*mockHolder       // nodes are the validators, all holding everything
	objects   map[[32]byte][]byte // objects are the stored bodies, by ID
	epoch     uint64              // epoch is the live epoch the nodes report
	submitted chan []byte         // submitted receives every body a client submits
}

// newTestCluster starts size nodes storing the given objects.
func newTestCluster(t *testing.T, size int, epoch uint64, objects ...[]byte) *testCluster {
	t.Helper()

	c := &testCluster{objects: make(map[[32]byte][]byte), epoch: epoch, submitted: make(chan []byte, 1)}
	for _, data := range objects {
		c.objects[[32]byte(types.GetRootAsObject(data, 0).IdBytes())] = data
	}

	for range size {
		h := newMockHolder(t, nil, false)
		h.node.OnRequest(func(_ *network.Peer, data []byte) ([]byte, error) { return c.answer(h, data) })
		c.nodes = append(c.nodes, h)
	}
	t.Cleanup(func() { closeHolders(c.nodes) })

	return c
}

// answer replies to the requests a daemon sends while it wraps a transaction.
func (c *testCluster) answer(h *mockHolder, data []byte) ([]byte, error) {
	if !network.IsClientMessage(data) {
		return c.attest(h, data)
	}

	switch tag, _ := network.MessageTag(data); tag {
	case network.MsgTagGetObject:
		req, err := network.DecodeGetObject(data)
		if err != nil {
			return nil, err
		}
		body, found := c.objects[req.ObjectID]
		return network.EncodeGetObjectResp(&network.GetObjectResponse{Found: found, Data: body}), nil

	case network.MsgTagGetValidators:
		return network.EncodeGetValidatorsResp(&network.GetValidatorsResponse{Epoch: c.epoch, Validators: c.validators()}), nil

	case network.MsgTagSubmitTx:
		req, err := network.DecodeSubmitTx(data)
		if err != nil {
			return nil, err
		}
		c.submitted <- bytes.Clone(req.Body)
		return network.EncodeSubmitTxResp(&network.SubmitTxResponse{Hash: make([]byte, 32)}), nil
	}

	return nil, fmt.Errorf("unexpected client request")
}

// attest signs the stored object a request names.
func (c *testCluster) attest(h *mockHolder, data []byte) ([]byte, error) {
	req, err := attest.DecodeRequest(data)
	if err != nil {
		return nil, err
	}

	hash := attest.ComputeObjectHash(types.GetRootAsObject(c.objects[req.ObjectID], 0))

	return attest.EncodePositiveResponse(&attest.PositiveResponse{Hash: hash, Signature: h.blsKey.Sign(hash[:])}), nil
}

// validators lists the nodes as a node reports them to clients.
func (c *testCluster) validators() []network.ValidatorEntry {
	entries := make([]network.ValidatorEntry, len(c.nodes))
	for i, h := range c.nodes {
		entries[i] = network.ValidatorEntry{Pubkey: h.pubkey, QUICAddr: h.node.Addr(), BLSPubkey: [48]byte(h.blsKey.PublicKeyBytes())}
	}

	return entries
}

// storedObject builds an object with every field set, so a field the daemon forgets
// to copy shows.
func storedObject(id byte, version uint64, replication uint16, parentKind byte) []byte {
	builder := flatbuffers.NewBuilder(256)

	idVec := builder.CreateByteVector(bytes.Repeat([]byte{id}, 32))
	ownerVec := builder.CreateByteVector(bytes.Repeat([]byte{0x5A}, 32))
	contentVec := builder.CreateByteVector([]byte{id, 1, 2, 3})

	types.ObjectStart(builder)
	types.ObjectAddId(builder, idVec)
	types.ObjectAddVersion(builder, version)
	types.ObjectAddOwner(builder, ownerVec)
	types.ObjectAddReplication(builder, replication)
	types.ObjectAddContent(builder, contentVec)
	types.ObjectAddFees(builder, 100+uint64(id))
	types.ObjectAddParentKind(builder, parentKind)
	builder.Finish(types.ObjectEnd(builder))

	return builder.FinishedBytes()
}

// refsTo references stored objects at their current version.
func refsTo(objects ...[]byte) []genesis.ObjectRefData {
	refs := make([]genesis.ObjectRefData, len(objects))
	for i, data := range objects {
		obj := types.GetRootAsObject(data, 0)
		refs[i] = genesis.ObjectRefData{ID: [32]byte(obj.IdBytes()), Version: obj.Version()}
	}

	return refs
}

// signCall signs a pod call naming the given objects.
func signCall(t *testing.T, mutable, read []genesis.ObjectRefData) []byte {
	t.Helper()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	pod := [32]byte{0x01}
	hash := blake3.Sum256(genesis.BuildUnsignedTxBytesWithRefs(pub, pod, "call", nil, nil, 1000, nil, mutable, read))

	builder := flatbuffers.NewBuilder(1024)
	builder.Finish(genesis.BuildTxTableWithRefs(builder, pub, pod, "call", nil, nil, 1000, nil, hash, ed25519.Sign(priv, hash[:]), mutable, read))

	return builder.FinishedBytes()
}

// TestSubmitTransaction_WrapperPassesEveryCommitRule submits a transaction naming
// replicated objects and a singleton, in an order no sort would give, and checks what
// reaches the node against the rules every node applies at commit: a copy and a proof
// for each replicated object, mutable references first, in reference order, and proofs
// the node's own verifier accepts over the copies. A copy missing one field, or two
// copies swapped, would have every node refuse every honest client.
func TestSubmitTransaction_WrapperPassesEveryCommitRule(t *testing.T) {
	const (
		epoch       = 7   // epoch is the live epoch, away from zero so a forgotten stamp shows
		epochLength = 100 // epochLength is the number of rounds per epoch
	)

	first, singleton, second := storedObject(0x31, 4, 4, 0), storedObject(0x51, 1, 0, 0), storedObject(0x12, 2, 3, 0)
	nested, last := storedObject(0x21, 9, 2, 1), storedObject(0x05, 3, 4, 0)

	c := newTestCluster(t, 4, epoch, first, singleton, second, nested, last)
	d := newDaemonWithHolders(c.nodes)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if _, err := d.SubmitTransaction(ctx, signCall(t, refsTo(first, singleton, second), refsTo(nested, last))); err != nil {
		t.Fatalf("submit: %v", err)
	}
	atx := types.GetRootAsAttestedTransaction(<-c.submitted, 0)

	want := [][]byte{first, second, nested, last}
	if atx.ObjectsLength() != len(want) || atx.ProofsLength() != len(want) {
		t.Fatalf("the wrapper carries %d copies and %d proofs, want %d of each", atx.ObjectsLength(), atx.ProofsLength(), len(want))
	}
	for i, data := range want {
		var obj types.Object
		var proof types.QuorumProof
		id := types.GetRootAsObject(data, 0).IdBytes()

		if !atx.Objects(&obj, i) || !bytes.Equal(obj.IdBytes(), id) {
			t.Errorf("copy %d is of %x, want %x", i, obj.IdBytes()[:1], id[:1])
		}
		if !atx.Proofs(&proof, i) || !bytes.Equal(proof.ObjectIdBytes(), id) {
			t.Errorf("proof %d is for %x, want %x", i, proof.ObjectIdBytes()[:1], id[:1])
		}
	}

	if err := validation.ValidateShape(atx.Transaction(nil)); err != nil {
		t.Errorf("the shape gate refuses an honest transaction: %v", err)
	}
	if err := validation.ValidateWrapper(atx); err != nil {
		t.Errorf("the shape gate refuses an honest wrapper: %v", err)
	}

	verifier := aggregation.NewATXVerifier(aggregation.EpochResolver{
		HoldersForEpoch:     func(e uint64) (*validators.ValidatorSet, bool) { return d.validatorSet, e == epoch },
		CommitEpochForRound: func(round uint64) uint64 { return round / epochLength },
		EpochLength:         epochLength,
		GraceRounds:         consensus.EpochGraceRounds,
	})
	if err := verifier.Verify(atx, epoch*epochLength+1); err != nil {
		t.Errorf("the node's verifier refuses an honest wrapper: %v", err)
	}
}
