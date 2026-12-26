package scenarios

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"BluePods/pkg/client"
	"BluePods/test/harness"
)

const (
	// epochsScenarioSize is the validator count for TestScenarioEpochs.
	epochsScenarioSize = 10

	// epochsLength makes boundaries land every ~20-30s so the scenario
	// crosses several within its budget.
	epochsLength = 50

	// epochsBoundaryTimeout bounds one wait for the next epoch boundary.
	epochsBoundaryTimeout = 3 * time.Minute

	// epochsReplication is how many nodes hold the object that changes hands.
	epochsReplication = 3

	// epochsMaxObjects bounds the search for an object held by a node about to leave:
	// about half of them are.
	epochsMaxObjects = 30
)

// TestScenarioEpochs drives a 10-node, 50-round-epoch cluster through the
// epoch lifecycle: transitions observed as a strictly increasing, contiguous
// epoch sequence on every node; rewards distribution observed as a typed
// event; the per-node supply identity checked across a boundary; and
// validator deregistration spread over two boundaries, witnessed by the
// epoch.transitioned removed list, then by the stake returned and the shrinking
// validator count; and an object whose holder leaves, taken over unchanged by the
// next one.
//
// The supply-identity step holds on every node across the boundary, because
// the nine non-founder registrations each stamp a zero deposit rather than an
// unpaid one.
func TestScenarioEpochs(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, epochsScenarioSize, harness.WithEpochLength(epochsLength))
	node0 := c.Node(0)
	cli := c.Client(0)

	t.Run("transitions_on_all_nodes", func(t *testing.T) {
		testEpochTransitions(t, c, node0)
	})

	t.Run("rewards_distributed", func(t *testing.T) {
		testRewardsDistributed(t, c, cli, node0)
	})

	t.Run("supply_identity_across_boundary", func(t *testing.T) {
		waitNextBoundary(t, node0)
		requireSupplyIdentity(t, c)
	})

	moving := createObjectLeavingItsHolders(t, c, cli, node0)

	t.Run("deregister_deferred_to_boundary", func(t *testing.T) {
		testDeregisterDeferred(t, c, cli, node0)
	})

	t.Run("objects_follow_their_holders", func(t *testing.T) {
		requireObjectAdopted(t, c, moving)
	})
}

// movingObject is a replicated object one of whose holders is about to leave.
type movingObject struct {
	id      [32]byte           // id is the object's ID
	holders map[int]bool       // holders are the nodes that store it before the departure
	body    *client.ObjectInfo // body is the object as they store it
}

// createObjectLeavingItsHolders creates objects until one is held by a node
// testDeregisterDeferred removes, and returns that one.
func createObjectLeavingItsHolders(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) movingObject {
	t.Helper()

	w, gasCoin := fundedWallet(stepCtx(t), t, cli, node0, 10_000_000)

	for i := range epochsMaxObjects {
		id, hash, err := w.CreateObject(cli, epochsReplication, []byte{byte(i)}, gasCoin)
		requireNoErr(t, err)
		requireVerdictAll(stepCtx(t), t, c, hash, true, "")
		waitHolders(stepCtx(t), t, c, id, epochsReplication)

		holders := holderSet(t, c, id)
		if !holders[epochsScenarioSize-2] && !holders[epochsScenarioSize-1] {
			continue
		}

		body, err := cli.GetObject(id)
		requireNoErr(t, err)

		return movingObject{id: id, holders: holders, body: body}
	}

	t.Fatalf("none of %d objects is held by a node about to leave", epochsMaxObjects)

	return movingObject{}
}

// requireObjectAdopted waits for a node that did not hold the object to announce it took
// a copy, and checks every copy in the cluster is the one its first holders had.
func requireObjectAdopted(t *testing.T, c *harness.Cluster, moving movingObject) {
	t.Helper()

	idHex := hex.EncodeToString(moving.id[:])

	ctx, cancel := context.WithTimeout(context.Background(), epochsBoundaryTimeout)
	defer cancel()

	ticker := time.NewTicker(eventPollInterval)
	defer ticker.Stop()

	for !adoptedByNewHolder(c, moving, idHex) {
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("no node took over object %s from the holders that left", idHex)
		}
	}

	for _, n := range c.Alive() {
		data, err := client.NewQUICTransport(n.QUICAddr).GetObjectLocal(moving.id)
		requireNoErr(t, err)
		if data == nil {
			continue
		}

		if got := client.ParseObject(data); !reflect.DeepEqual(got, moving.body) {
			t.Fatalf("node %d holds %+v, want %+v", n.Index, got, moving.body)
		}
	}
}

// adoptedByNewHolder reports whether a node outside the object's first holders recorded
// its adoption.
func adoptedByNewHolder(c *harness.Cluster, moving movingObject, idHex string) bool {
	for _, n := range c.Alive() {
		if moving.holders[n.Index] {
			continue
		}

		for _, ev := range n.Journal().Events("state.object.adopted") {
			if ev.Attrs["object"] == idHex {
				return true
			}
		}
	}

	return false
}

// waitNextBoundary blocks until node0 records one more epoch.transitioned
// than it has now.
func waitNextBoundary(t *testing.T, node0 *harness.Node) {
	t.Helper()

	seen := len(node0.Journal().Events("epoch.transitioned"))

	ctx, cancel := context.WithTimeout(context.Background(), epochsBoundaryTimeout)
	defer cancel()

	waitEventCount(ctx, t, node0, "epoch.transitioned", seen+1)
}

// testEpochTransitions waits until every node observed a common boundary,
// then asserts each node's epoch.transitioned sequence is strictly
// increasing and contiguous from the first epoch it observed: identical
// history, allowing only a late join's truncated prefix.
func testEpochTransitions(t *testing.T, c *harness.Cluster, node0 *harness.Node) {
	t.Helper()

	waitNextBoundary(t, node0)

	latest := latestEpoch(node0)

	ctx, cancel := context.WithTimeout(context.Background(), epochsBoundaryTimeout)
	defer cancel()

	if err := c.WaitAll(ctx, "epoch.transitioned", harness.AttrGE("epoch", latest)); err != nil {
		c.Dump(t)
		t.Fatalf("not every node reached epoch %d: %v", latest, err)
	}

	for _, n := range c.Alive() {
		requireContiguousEpochs(t, n)
	}
}

// latestEpoch returns the highest epoch node0 has transitioned to.
func latestEpoch(node0 *harness.Node) uint64 {
	var latest uint64
	for _, ev := range node0.Journal().Events("epoch.transitioned") {
		if e, ok := ev.Attrs["epoch"].(float64); ok && uint64(e) > latest {
			latest = uint64(e)
		}
	}

	return latest
}

// requireContiguousEpochs asserts one node's observed epoch sequence is
// strictly increasing with no gaps.
func requireContiguousEpochs(t *testing.T, n *harness.Node) {
	t.Helper()

	events := n.Journal().Events("epoch.transitioned")
	prev := uint64(0)

	for i, ev := range events {
		e, ok := ev.Attrs["epoch"].(float64)
		if !ok {
			t.Fatalf("node %d: epoch.transitioned without numeric epoch: %v", n.Index, ev.Attrs)
		}

		epoch := uint64(e)
		if i > 0 && epoch != prev+1 {
			t.Fatalf("node %d: epoch sequence broken: %d follows %d", n.Index, epoch, prev)
		}
		prev = epoch
	}

	if len(events) == 0 {
		t.Fatalf("node %d: no epoch.transitioned observed", n.Index)
	}
}

// testRewardsDistributed drives one fee-bearing transaction (so the epoch
// pool is non-empty), waits for the next boundary, and asserts the
// epoch.rewards.distributed event fires with a positive pool.
func testRewardsDistributed(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) {
	t.Helper()

	w, coinID := fundedWallet(stepCtx(t), t, cli, node0, 1_000_000)

	_, hash, err := w.Split(cli, coinID, 1_000, client.NewWallet().Pubkey())
	requireNoErr(t, err)
	requireCommittedSuccess(stepCtx(t), t, node0, hash)

	seen := len(node0.Journal().Events("epoch.rewards.distributed"))

	ctx, cancel := context.WithTimeout(context.Background(), epochsBoundaryTimeout)
	defer cancel()

	waitEventCount(ctx, t, node0, "epoch.rewards.distributed", seen+1)

	events := node0.Journal().Events("epoch.rewards.distributed")
	last := events[len(events)-1]

	if pool, ok := last.Attrs["pool"].(float64); !ok || pool <= 0 {
		t.Fatalf("rewards distributed with no positive pool: %v", last.Attrs)
	}
}

// testDeregisterDeferred deregisters the last two validators and asserts the
// departure waits for the boundaries: the typed deregistration events land at
// commit, both pubkeys appear in subsequent epoch.transitioned removed lists,
// where they lose their seat, and each gets its stake back only at a later
// boundary, once its last epoch is paid. The validator count drops then.
func testDeregisterDeferred(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) {
	t.Helper()

	removedKeys := make(map[string]bool)

	for _, idx := range []int{epochsScenarioSize - 2, epochsScenarioSize - 1} {
		w := walletFromNodeKey(t, c.Node(idx))
		pub := w.Pubkey()
		pubHex := hex.EncodeToString(pub[:])
		removedKeys[pubHex] = true

		requireNoErr(t, w.DeregisterValidator(cli))

		ev, err := node0.WaitEvent(stepCtx(t), "epoch.validator.deregistered", harness.Attr("validator", pubHex))
		requireNoErr(t, err)
		_ = ev
	}

	waitRemovedAtBoundary(t, node0, removedKeys)

	ctx, cancel := context.WithTimeout(context.Background(), epochsBoundaryTimeout)
	defer cancel()

	for validator := range removedKeys {
		released, err := node0.WaitEvent(ctx, "stake.released", harness.Attr("validator", validator))
		requireNoErr(t, err)
		requireReleasedAfterSeat(t, node0, validator, released)
	}

	status, err := cli.Status()
	requireNoErr(t, err)
	if int(status.Validators) != epochsScenarioSize-2 {
		t.Fatalf("validator count after removal boundaries: got %d, want %d", status.Validators, epochsScenarioSize-2)
	}
}

// requireReleasedAfterSeat fails the test unless validator's stake came back after the
// boundary that took its seat, and not in the same one.
func requireReleasedAfterSeat(t *testing.T, node0 *harness.Node, validator string, released harness.Event) {
	t.Helper()

	for _, ev := range node0.Journal().Events("epoch.transitioned") {
		if slices.Contains(attrStrings(ev.Attrs["removed"]), validator) {
			if released.Time.Before(ev.Time) {
				t.Fatalf("validator %s got its stake back at the boundary that took its seat", validator[:8])
			}
			return
		}
	}

	t.Fatalf("validator %s got its stake back without losing its seat", validator[:8])
}

// waitRemovedAtBoundary waits for epoch boundaries until every pubkey in
// keys has appeared in some epoch.transitioned removed list, bounded by a
// few boundaries' worth of time.
func waitRemovedAtBoundary(t *testing.T, node0 *harness.Node, keys map[string]bool) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 2*epochsBoundaryTimeout)
	defer cancel()

	ticker := time.NewTicker(eventPollInterval)
	defer ticker.Stop()

	for {
		pending := len(keys)
		for _, ev := range node0.Journal().Events("epoch.transitioned") {
			for _, removed := range attrStrings(ev.Attrs["removed"]) {
				if keys[removed] {
					pending--
				}
			}
		}

		if pending <= 0 {
			return
		}

		select {
		case <-ticker.C:
			continue
		case <-ctx.Done():
			t.Fatalf("deregistered validators never appeared in epoch.transitioned removed lists (%d pending)", pending)
			return
		}
	}
}

// attrStrings coerces a JSON-decoded event attribute into a string slice
// (slog.Any([]string) decodes as []any of strings).
func attrStrings(v any) []string {
	items, ok := v.([]any)
	if !ok {
		return nil
	}

	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}

	return out
}

// walletFromNodeKey loads a node's Ed25519 key file into a wallet, so
// validator-identity transactions (deregister) can be signed with the node's
// real on-chain identity.
func walletFromNodeKey(t *testing.T, n *harness.Node) *client.Wallet {
	t.Helper()

	data, err := os.ReadFile(n.KeyPath)
	requireNoErr(t, err)
	if len(data) != ed25519.PrivateKeySize {
		t.Fatalf("node %d key file has unexpected size %d", n.Index, len(data))
	}

	return client.NewWalletFromKey(ed25519.PrivateKey(data))
}
