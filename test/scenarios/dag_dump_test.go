package scenarios

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"BluePods/internal/network"
	"BluePods/internal/types"
	"BluePods/test/harness"
)

// dumpDAGOnFailure logs, when the test fails, who cited whom around the round each node
// stopped committing at. Diagnosis only.
func dumpDAGOnFailure(t *testing.T, c *harness.Cluster) {
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}

		for _, n := range c.Alive() {
			if err := dumpDAG(t, c, n); err != nil {
				t.Logf("dag node %d: %v", n.Index, err)
			}
		}
	})
}

// dumpDAG logs the vertices one node holds around its committed frontier.
func dumpDAG(t *testing.T, c *harness.Cluster, n *harness.Node) error {
	status, err := c.Client(n.Index).Status()
	if err != nil {
		return err
	}
	t.Logf("dag node %d: round=%d committed=%d strictStart=%d", n.Index, status.Round, status.LastCommitted, status.StrictStart)

	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	stranger, err := network.NewNode(network.Config{PrivateKey: key, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		return err
	}
	defer stranger.Close()
	if err := stranger.Start(); err != nil {
		return err
	}
	peer, err := stranger.Connect(n.QUICAddr)
	if err != nil {
		return err
	}

	for round := status.LastCommitted - min(status.LastCommitted, 8); round <= min(status.LastCommitted+30, status.Round); round++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		answer, err := peer.Request(ctx, network.EncodeGetVertexRange(&network.GetVertexRangeRequest{From: round, To: round}))
		cancel()
		if err != nil {
			return err
		}
		resp, err := network.DecodeGetVertexRangeResp(answer)
		if err != nil {
			return err
		}
		t.Logf("dag node %d round %d: %s", n.Index, round, describeVertices(resp.Vertices))
	}

	return nil
}

// describeVertices renders each vertex as its producer, its hash, and the producers and
// hashes it cites.
func describeVertices(vertices [][]byte) string {
	sort.Slice(vertices, func(i, j int) bool {
		a, b := types.GetRootAsVertex(vertices[i], 0), types.GetRootAsVertex(vertices[j], 0)
		return bytes.Compare(a.ProducerBytes(), b.ProducerBytes()) < 0
	})

	var out []string
	for _, data := range vertices {
		v := types.GetRootAsVertex(data, 0)

		var parents []string
		var link types.VertexLink
		for i := range v.ParentsLength() {
			v.Parents(&link, i)
			parents = append(parents, fmt.Sprintf("%x:%x", link.ProducerBytes()[:2], link.HashBytes()[:2]))
		}
		sort.Strings(parents)
		out = append(out, fmt.Sprintf("%x:%x<-[%s]", v.ProducerBytes()[:2], v.HashBytes()[:2], strings.Join(parents, " ")))
	}

	return strings.Join(out, "  ")
}
