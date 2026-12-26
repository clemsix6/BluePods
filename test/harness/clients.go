package harness

import "BluePods/pkg/client"

// Client creates a client.Client connected to node i.
func (c *Cluster) Client(i int) *client.Client {
	c.t.Helper()

	return c.clientFor(c.Node(i))
}

// clientFor creates a client.Client connected to n, failing the test on
// error. Callers that must keep going or degrade gracefully when a node is
// unreachable (fingerprint polling, diagnostics) use newClientFor instead.
func (c *Cluster) clientFor(n *Node) *client.Client {
	c.t.Helper()

	cli, err := c.newClientFor(n)
	if err != nil {
		c.t.Fatalf("client for node %d: %v", n.Index, err)
	}

	return cli
}

// newClientFor returns a client.Client connected to n without failing the
// test on error, creating and caching one the first time n is asked for.
// NewClient pays a connect-and-status round trip; QUICTransport dials fresh
// per RPC rather than holding a persistent connection, and a node's
// QUICAddr never changes across restarts, so one cached client per node
// index is safe to reuse for the cluster's lifetime — sparing repeated
// callers (fingerprint polling chief among them) that round trip on every
// call.
func (c *Cluster) newClientFor(n *Node) (*client.Client, error) {
	c.clientsMu.Lock()
	defer c.clientsMu.Unlock()

	if cli, ok := c.clients[n.Index]; ok {
		return cli, nil
	}

	cli, err := client.NewClient(n.QUICAddr, c.systemPodID)
	if err != nil {
		return nil, err
	}

	if c.clients == nil {
		c.clients = make(map[int]*client.Client)
	}
	c.clients[n.Index] = cli

	return cli, nil
}
