package harness

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/zeebo/blake3"

	"BluePods/pkg/client"
)

// startTimeout bounds each wait for a node that starts: to be ready, to sync, to
// commit its first round.
const startTimeout = 60 * time.Second

// Cluster manages a group of real node processes for one scenario: their
// startup, client access, kill/restart/spawn, network partitioning, and the
// teardown invariant check.
type Cluster struct {
	t *testing.T // t is the owning test

	dir         string   // dir is the cluster's base temp directory (each node gets a subdirectory)
	binaryPath  string   // binaryPath is the compiled node binary, shared across the cluster
	systemPod   string   // systemPod is the path to the system pod WASM
	systemPodID [32]byte // systemPodID is the system pod ID (BLAKE3 of the WASM)
	network     string   // network is the path of the network file every node is given

	mu    sync.Mutex // mu guards nodes (Spawn appends to it)
	nodes []*Node    // nodes is every node of the cluster, founders first, indexed by position

	liars map[string]bool // liars holds the key, as hex, of every validator a Liar speaks for

	clientsMu sync.Mutex             // clientsMu guards clients
	clients   map[int]*client.Client // clients caches one client.Client per node index, keyed by Node.Index
}

// NewCluster founds a network of size real node processes: it gives each its key,
// writes the network file that names them all, starts them at once with the same
// arguments, and waits until every one of them is ready and has committed a round. The
// founders hold equal stakes, and node 0 also holds the reserve the faucet draws from.
//
// Teardown runs last registered first, so the invariants are checked over nodes that are
// still alive, and only for a cluster that did start.
func NewCluster(t *testing.T, size int, opts ...Option) *Cluster {
	t.Helper()

	if size < 1 {
		t.Fatalf("cluster size must be at least 1, got %d", size)
	}

	c := &Cluster{t: t}
	if err := c.prepare(); err != nil {
		t.Fatalf("prepare cluster: %v", err)
	}
	if err := c.found(size, resolveOptions(opts)); err != nil {
		t.Fatalf("found cluster: %v", err)
	}

	t.Cleanup(c.stopAll)
	c.startFounders(c.Nodes()[:size])
	t.Cleanup(func() { c.CheckInvariants(t) })

	return c
}

// prepare builds what the nodes run and the directory they run in.
func (c *Cluster) prepare() error {
	var err error

	if c.binaryPath, err = nodeBinary(); err != nil {
		return fmt.Errorf("build node binary:\n%w", err)
	}
	if c.systemPod, err = systemPodPath(); err != nil {
		return fmt.Errorf("locate system pod:\n%w", err)
	}

	pod, err := os.ReadFile(c.systemPod)
	if err != nil {
		return fmt.Errorf("read system pod:\n%w", err)
	}
	c.systemPodID = blake3.Sum256(pod)

	if c.dir, err = os.MkdirTemp(c.t.ArtifactDir(), "cluster-"); err != nil {
		return fmt.Errorf("create cluster dir:\n%w", err)
	}
	c.network = filepath.Join(c.dir, "network.json")

	return nil
}

// found creates the founders, those that will start late included, and writes the
// network file that names them. It starts none.
func (c *Cluster) found(size int, o clusterOpts) error {
	for i := range size + o.lateFounders {
		n, err := c.newNode(i)
		if err != nil {
			return err
		}
		c.nodes = append(c.nodes, n)
	}

	return writeNetwork(c.network, c.nodes, c.systemPodID, o)
}

// startFounders starts founders from the network file, all at once: each needs the
// others to commit. It returns once every one of them is ready and has committed a round.
func (c *Cluster) startFounders(founders []*Node) {
	c.t.Helper()

	for _, n := range founders {
		if err := n.Start(c.nodeArgs()); err != nil {
			c.t.Fatalf("start founder: %v", err)
		}
	}

	for _, n := range founders {
		c.waitStart(n, "node.ready")
		c.waitStart(n, "consensus.anchor.committed")
	}
}

// nodeArgs returns the settings every node of the cluster shares, which are all a
// founder needs. A node that joins adds its upstream, its trust anchor and its mode.
func (c *Cluster) nodeArgs() NodeArgs {
	return NodeArgs{Network: c.network, SystemPod: c.systemPod}
}

// newNode allocates a port and creates a node under the cluster's directory, without
// starting it.
func (c *Cluster) newNode(index int) (*Node, error) {
	port, err := allocatePort()
	if err != nil {
		return nil, fmt.Errorf("allocate port for node %d:\n%w", index, err)
	}

	dir := filepath.Join(c.dir, fmt.Sprintf("node-%d", index))

	n, err := newNode(index, dir, c.binaryPath, fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return nil, fmt.Errorf("create node %d:\n%w", index, err)
	}

	return n, nil
}

// waitStart blocks until n, which is starting, records the event name, dumping
// diagnostics and failing the test on timeout.
func (c *Cluster) waitStart(n *Node, name string, preds ...Pred) {
	c.t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()

	if _, err := n.WaitEvent(ctx, name, preds...); err != nil {
		c.Dump(c.t)
		c.t.Fatalf("node %d started and never recorded %s: %v", n.Index, name, err)
	}
}

// stopAll gracefully stops every node, in parallel.
func (c *Cluster) stopAll() {
	var wg sync.WaitGroup
	for _, n := range c.Nodes() {
		wg.Go(func() { n.Stop() })
	}
	wg.Wait()
}

// Node returns a node by index.
func (c *Cluster) Node(i int) *Node {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.nodes[i]
}

// Nodes returns every node of the cluster, whether it runs or not. A founder that has
// yet to start is one of them.
func (c *Cluster) Nodes() []*Node {
	c.mu.Lock()
	defer c.mu.Unlock()

	return append([]*Node{}, c.nodes...)
}

// Alive returns every currently-alive node.
func (c *Cluster) Alive() []*Node {
	var out []*Node
	for _, n := range c.Nodes() {
		if n.Alive() {
			out = append(out, n)
		}
	}

	return out
}

// SystemPod returns the system pod ID every client and daemon in the
// cluster is configured with.
func (c *Cluster) SystemPod() [32]byte { return c.systemPodID }

// WaitAll blocks until every alive node has recorded an event matching name
// and preds, or ctx ends.
func (c *Cluster) WaitAll(ctx context.Context, name string, preds ...Pred) error {
	for _, n := range c.Alive() {
		if _, err := n.WaitEvent(ctx, name, preds...); err != nil {
			return fmt.Errorf("node %d: wait %q:\n%w", n.Index, name, err)
		}
	}

	return nil
}
