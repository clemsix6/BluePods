package scenarios

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"slices"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/genesis"
	"BluePods/internal/types"
	"BluePods/pkg/client"
	"BluePods/pkg/daemon"
	"BluePods/test/harness"
)

// testForgedWrapperIsRefused wraps correctly signed transactions the way their
// sender never would: with a copy of the object nobody attested, without the object
// at all, or with a richer copy of a coin every node already holds. The wrapper is
// not signed, so each one costs its author nothing. Every node must refuse it, and
// must still accept the very same transaction under an honest wrapper afterwards.
func testForgedWrapperIsRefused(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) {
	t.Helper()

	key := newHostileKey(t)
	owner := client.NewWalletFromKey(key)
	gas := fundWallet(t, cli, node0, owner)
	coin := fundWallet(t, cli, node0, owner)

	objectID, created, err := owner.CreateObject(cli, aggReplication, []byte("before"), gas)
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, created, true, "")
	waitHolders(stepCtx(t), t, c, objectID, aggReplication)

	write := func(content string) hostileTx {
		return hostileTx{key: key, pod: cli.SystemPod(), fn: "set_object", gasCoin: gas[:],
			args: append(objectID[:], borshBytes([]byte(content))...), refs: []genesis.ObjectRefData{currentRef(t, cli, objectID)}}
	}

	forged := forgedCopy(t, cli, objectID, borshBytes([]byte("forged")))
	requireRefusedThenAccepted(t, c, node0, write("first"), forged)
	requireRefusedThenAccepted(t, c, node0, write("second"))

	split := hostileTx{key: key, pod: cli.SystemPod(), fn: "split", reps: []uint16{0}, gasCoin: gas[:],
		args: genesis.EncodeSplitArgs(1000, owner.Pubkey()), refs: []genesis.ObjectRefData{currentRef(t, cli, coin)}}
	rich := forgedCopy(t, cli, coin, binary.LittleEndian.AppendUint64(nil, 1000*hostileFunding))
	requireRefusedThenAccepted(t, c, node0, split, rich)

	requireNoErr(t, owner.RefreshCoin(cli, coin))
	if balance := owner.GetCoin(coin).Balance; balance != hostileFunding-1000 {
		t.Fatalf("coin balance = %d after one split of 1000, want %d", balance, hostileFunding-1000)
	}

	requireOwnerCanWrite(t, c, cli, owner, gas, objectID)
}

// testDoubledReferenceIsRefused merges a coin with itself, by naming it a second time
// beside a made-up domain name. Every node must refuse the transaction where it is
// submitted, bare or already wrapped. The owner then merges the same coins honestly,
// and must end with exactly what the two held.
func testDoubledReferenceIsRefused(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) {
	t.Helper()

	key := newHostileKey(t)
	owner := client.NewWalletFromKey(key)
	gas := fundWallet(t, cli, node0, owner)
	into := fundWallet(t, cli, node0, owner)
	coin := fundWallet(t, cli, node0, owner)

	again := currentRef(t, cli, coin)
	again.Domain = "made.up"
	merge := hostileTx{key: key, pod: cli.SystemPod(), fn: "merge", gasCoin: gas[:],
		refs: []genesis.ObjectRefData{currentRef(t, cli, into), currentRef(t, cli, coin)}}

	doubled := merge
	doubled.refs = append(slices.Clone(merge.refs), again)
	raw, _ := buildHostileTx(doubled)

	for _, n := range c.Alive() {
		for form, body := range map[string][]byte{"bare": raw, "wrapped": genesis.WrapInATX(raw)} {
			if _, err := client.NewQUICTransport(n.QUICAddr).SubmitTx(body); err == nil {
				t.Fatalf("node %d took a %s transaction naming one coin twice", n.Index, form)
			}
		}
	}

	requireVerdictAll(stepCtx(t), t, c, submitHostile(t, node0, merge), true, "")
	requireNoErr(t, owner.RefreshCoin(cli, into))
	if balance := owner.GetCoin(into).Balance; balance != 2*hostileFunding {
		t.Fatalf("merging two coins of %d gives %d", hostileFunding, balance)
	}

	requireOwnerCanSpend(t, c, cli, owner, into)
}

// requireRefusedThenAccepted submits a signed transaction under a wrapper carrying
// the given copies without a proof, asserts every node refuses it, then submits the
// same transaction through an honest daemon and asserts every node accepts it.
func requireRefusedThenAccepted(t *testing.T, c *harness.Cluster, n *harness.Node, tx hostileTx, copies ...*client.ObjectInfo) {
	t.Helper()

	raw, hash := buildHostileTx(tx)

	_, err := client.NewQUICTransport(n.QUICAddr).SubmitTx(wrapUnproven(raw, copies))
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, false, "proof_failed")

	d, err := daemon.New([]string{n.QUICAddr})
	requireNoErr(t, err)
	_, err = d.SubmitTransaction(stepCtx(t), raw)
	requireNoErr(t, err)
	requireAcceptedAll(stepCtx(t), t, c, hash)
}

// requireAcceptedAll waits for every alive node to commit hash successfully, whatever
// verdicts it recorded for the same hash before.
func requireAcceptedAll(ctx context.Context, t *testing.T, c *harness.Cluster, hash [32]byte) {
	t.Helper()

	for _, n := range c.Alive() {
		_, err := n.WaitEvent(ctx, "tx.committed", harness.Attr("tx", hex.EncodeToString(hash[:])), harness.Attr("success", true))
		if err != nil {
			c.Dump(t)
			t.Fatalf("node %d never accepted %x under an honest wrapper: %v", n.Index, hash[:4], err)
		}
	}
}

// currentRef references an object at the version clients read.
func currentRef(t *testing.T, cli *client.Client, id [32]byte) genesis.ObjectRefData {
	t.Helper()

	obj, err := cli.GetObject(id)
	requireNoErr(t, err)

	return genesis.ObjectRefData{ID: id, Version: obj.Version}
}

// forgedCopy returns an object exactly as it is stored, but for its content.
func forgedCopy(t *testing.T, cli *client.Client, id [32]byte, content []byte) *client.ObjectInfo {
	t.Helper()

	obj, err := cli.GetObject(id)
	requireNoErr(t, err)
	obj.Content = content

	return obj
}

// wrapUnproven wraps a signed transaction with object copies and no proof.
func wrapUnproven(rawTx []byte, copies []*client.ObjectInfo) []byte {
	builder := flatbuffers.NewBuilder(len(rawTx) + 1024)
	txOffset := genesis.RebuildTxInBuilder(builder, types.GetRootAsTransaction(rawTx, 0))

	offsets := make([]flatbuffers.UOffsetT, len(copies))
	for i, obj := range copies {
		offsets[i] = buildCopy(builder, obj)
	}

	types.AttestedTransactionStartObjectsVector(builder, len(offsets))
	for i := len(offsets) - 1; i >= 0; i-- {
		builder.PrependUOffsetT(offsets[i])
	}
	objectsVec := builder.EndVector(len(offsets))

	types.AttestedTransactionStart(builder)
	types.AttestedTransactionAddTransaction(builder, txOffset)
	types.AttestedTransactionAddObjects(builder, objectsVec)
	builder.Finish(types.AttestedTransactionEnd(builder))

	return builder.FinishedBytes()
}

// buildCopy writes an object copy into the builder.
func buildCopy(builder *flatbuffers.Builder, obj *client.ObjectInfo) flatbuffers.UOffsetT {
	idVec := builder.CreateByteVector(obj.ID[:])
	ownerVec := builder.CreateByteVector(obj.Owner[:])
	contentVec := builder.CreateByteVector(obj.Content)

	types.ObjectStart(builder)
	types.ObjectAddId(builder, idVec)
	types.ObjectAddVersion(builder, obj.Version)
	types.ObjectAddOwner(builder, ownerVec)
	types.ObjectAddReplication(builder, obj.Replication)
	types.ObjectAddContent(builder, contentVec)

	return types.ObjectEnd(builder)
}

// borshBytes encodes a Borsh byte vector.
func borshBytes(content []byte) []byte {
	return append(binary.LittleEndian.AppendUint32(nil, uint32(len(content))), content...)
}
