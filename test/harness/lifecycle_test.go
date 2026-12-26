package harness

import (
	"context"
	"encoding/hex"
	"testing"

	"BluePods/pkg/client"
)

// commitEverywhere has the faucet of node 0 grant a coin and waits for every alive node
// to accept the transaction.
func commitEverywhere(t *testing.T, c *Cluster) {
	t.Helper()

	_, hash, err := c.Client(0).Faucet(client.NewWallet().Pubkey(), 1_000)
	if err != nil {
		t.Fatalf("faucet: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()

	if err := c.WaitAll(ctx, "tx.committed", Attr("tx", hex.EncodeToString(hash[:])), Attr("success", true)); err != nil {
		t.Fatalf("wait for the commit on every node: %v", err)
	}
}

// TestClusterStartsALateFounder leaves one founder of the file out of the first start.
// The others run without it, and it catches up with no sync.
func TestClusterStartsALateFounder(t *testing.T) {
	const late = 3
	c := NewCluster(t, late, WithLateFounders(1))

	if got := len(c.Alive()); got != late {
		t.Fatalf("%d nodes run, want %d without the late founder", got, late)
	}
	commitEverywhere(t, c)

	c.StartFounder(late)
	requireFounded(t, c.Node(late))
	if got := len(c.Alive()); got != late+1 {
		t.Fatalf("%d nodes run, want %d with the late founder", got, late+1)
	}
	commitEverywhere(t, c)
}

// TestClusterFounderLosesItsDisk empties the data directory of a stopped founder: it must
// refuse to start from the file, and come back once it is given an upstream.
func TestClusterFounderLosesItsDisk(t *testing.T) {
	const lost = 2
	c := NewCluster(t, 4)

	if err := c.Node(lost).Stop(); err != nil {
		t.Fatalf("stop: %v", err)
	}
	c.LoseDisk(lost)
	if err := c.Node(lost).Restart(); err != nil {
		t.Fatalf("restart: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()

	code, err := c.Node(lost).WaitExit(ctx)
	if err != nil || code != 1 {
		t.Fatalf("the founder that lost its disk exited with code %d (%v), want 1", code, err)
	}

	c.Resync(lost)
	if got := len(c.Node(lost).Journal().Events("sync.completed")); got != 1 {
		t.Fatalf("the founder that lost its disk recorded %d sync.completed events, want 1", got)
	}
	commitEverywhere(t, c)
}
