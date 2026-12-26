package harness

import (
	"fmt"
	"os"
)

// Kill hard-kills node i.
func (c *Cluster) Kill(i int) {
	c.Node(i).Kill()
}

// Restart starts node i again with the same key, data directory, port and arguments,
// and waits for it to become ready in its new journal segment. It is the same for every
// node: one that has been running resumes from the committed state in that directory, so
// it needs no upstream, syncs nothing and verifies nothing. The arguments a node joined
// with are still passed, and go unused.
func (c *Cluster) Restart(i int) {
	c.t.Helper()

	n := c.Node(i)
	nextSeg := n.Journal().currentSegment() + 1

	if err := n.Restart(); err != nil {
		c.t.Fatalf("restart node %d: %v", i, err)
	}

	c.waitStart(n, "node.ready", func(e Event) bool { return e.Seg >= nextSeg })
}

// StartFounder starts founder i, one that WithLateFounders kept out of the first start,
// and waits for it to be ready and to commit a round. It starts from the network file as
// the others did, and gets the rounds it missed from them.
func (c *Cluster) StartFounder(i int) {
	c.t.Helper()

	c.startFounders([]*Node{c.Node(i)})
}

// LoseDisk leaves node i, which must be stopped, with an empty data directory for its
// next start. It keeps its key, its port and its arguments. The directory it had stays
// where it is, with its logs.
func (c *Cluster) LoseDisk(i int) {
	c.t.Helper()

	n := c.Node(i)
	if n.Alive() {
		c.t.Fatalf("node %d cannot lose its disk while it runs", i)
	}

	dir, err := os.MkdirTemp(c.dir, fmt.Sprintf("node-%d-", i))
	if err != nil {
		c.t.Fatalf("create an empty directory for node %d: %v", i, err)
	}
	n.Dir = dir
}

// Resync starts node i, which lost its disk, with an upstream and a checkpoint read off
// it, as its operator would, and waits for it to be ready.
func (c *Cluster) Resync(i int) {
	c.t.Helper()

	c.Node(i).setArgs(c.joinArgs())
	c.Restart(i)
}

// Spawn starts a brand-new node that registers and syncs against the
// cluster, waiting for it to report sync.completed before returning. The
// newcomer pins a real checkpoint read off the node it syncs from, so
// sync.completed here means the verified path completed — a spawned node that
// cannot prove its snapshot never reaches it.
func (c *Cluster) Spawn() *Node {
	c.t.Helper()

	n := c.addNode(c.joinArgs())
	c.waitStart(n, "sync.completed")

	return n
}

// SpawnListener starts a brand-new node in listener mode against the cluster,
// under the same verified join as Spawn, and waits for it to report node.ready:
// it never registers, so nothing else tells that it is up and answering. It is
// a node like any other to Alive and to the teardown invariants, which require
// it to hold the same state as the validators.
func (c *Cluster) SpawnListener() *Node {
	c.t.Helper()

	args := c.joinArgs()
	args.Listener = true

	n := c.addNode(args)
	c.waitStart(n, "node.ready")

	return n
}

// SpawnWithCheckpoint starts a brand-new node against the cluster, exactly
// like Spawn, except the caller supplies the checkpoint value directly
// instead of it being derived from an alive node's own published root — the
// hook a scenario needs to exercise the refusal path with a checkpoint that
// names no committee the cluster actually has. An empty one leaves the join to
// the founders of the network file. Unlike Spawn it does not wait
// for sync.completed: a wrong checkpoint means that event never arrives (the
// node's own fail-closed gate exits it first), so the caller asserts on the
// returned node's journal instead.
func (c *Cluster) SpawnWithCheckpoint(checkpoint string) *Node {
	c.t.Helper()

	args := c.joinArgs()
	args.TrustCheckpoint = checkpoint

	return c.addNode(args)
}

// addNode adds a node to the cluster and starts it with args.
func (c *Cluster) addNode(args NodeArgs) *Node {
	c.t.Helper()

	c.mu.Lock()
	defer c.mu.Unlock()

	n, err := c.newNode(len(c.nodes))
	if err != nil {
		c.t.Fatalf("add node: %v", err)
	}
	if err := n.Start(args); err != nil {
		c.t.Fatalf("add node: %v", err)
	}
	c.nodes = append(c.nodes, n)

	return n
}

// joinArgs returns the arguments of a node that joins the running cluster: it syncs from
// the first alive node and is judged against the checkpoint that node published. The
// same node answers for the state and for the set that judges it, and a checkpoint read
// anywhere else in the cluster would have the same value (the frozen set is
// network-wide).
func (c *Cluster) joinArgs() NodeArgs {
	c.t.Helper()

	alive := c.Alive()
	if len(alive) == 0 {
		c.t.Fatal("no alive node to sync from")
	}

	args := c.nodeArgs()
	args.BootstrapAddr = alive[0].QUICAddr
	args.TrustCheckpoint = c.trustCheckpointFrom(alive[0])

	return args
}

// trustCheckpointFrom reads the checkpoint an operator would publish from a
// running node: the newest epoch.validators.frozen event it emitted, which
// carries the epoch and that epoch's validator-set root. Newest, not first:
// the root is republished on every freeze, and an older one names a committee
// the joiner may no longer hold.
func (c *Cluster) trustCheckpointFrom(source *Node) string {
	c.t.Helper()

	published := source.Journal().Events("epoch.validators.frozen")
	if len(published) == 0 {
		c.Dump(c.t)
		c.t.Fatalf("node %d published no epoch.validators.frozen event: nothing to pin a verified join to", source.Index)
	}

	last := published[len(published)-1]

	epoch, ok := toFloat64(last.Attrs["epoch"])
	root, isString := last.Attrs["root"].(string)
	if !ok || !isString || root == "" {
		c.t.Fatalf("node %d published a malformed checkpoint event: %v", source.Index, last.Attrs)
	}

	return fmt.Sprintf("%d:%s", uint64(epoch), root)
}
