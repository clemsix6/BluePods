package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"BluePods/internal/consensus"
	"BluePods/internal/genesis"
	"BluePods/internal/logger"
	"BluePods/internal/network"
)

// A founder that lost its disk looks exactly like one that starts for the first time. Were
// it to start from the network file again, it would sign its first rounds twice. The other
// founders know the difference: they hold what it signed.

// questionLimits bounds the question a founder asks the others before its first start.
type questionLimits struct {
	request time.Duration // request bounds one try with one founder
	pause   time.Duration // pause is the wait between two tries
	tries   int           // tries is how many times a founder is asked before giving up on it
}

// foundingLimits are the limits a node starts with.
var foundingLimits = questionLimits{
	request: vertexFetchTimeout,
	pause:   500 * time.Millisecond,
	tries:   3,
}

// answerHoldingNothing has the node answer the question of the other founders while it
// asks its own: it holds no vertex. It refuses any other request, and handles no gossip.
func (n *Node) answerHoldingNothing() {
	n.network.OnRequest(func(_ *network.Peer, data []byte) ([]byte, error) {
		if _, err := network.DecodeGetLastVertex(data); err != nil {
			return nil, errors.New("this node has not started yet")
		}

		return network.EncodeGetLastVertexResp(&network.GetLastVertexResponse{}), nil
	})
}

// handleGetLastVertex answers a founder that asks whether it signed before: the last
// vertex this node holds from it, and the lowest round this node holds. The vertex is read
// first. Rounds only ever leave by the bottom, so one removed in between raises the round
// answered, and its absence never passes for a vertex nobody signed.
func (n *Node) handleGetLastVertex(data []byte) ([]byte, error) {
	req, err := network.DecodeGetLastVertex(data)
	if err != nil {
		return nil, err
	}

	// A node still building its engine cannot say what it holds, and must not say nothing.
	if n.dag == nil {
		return nil, errors.New("consensus not available")
	}

	resp := &network.GetLastVertexResponse{Vertex: n.dag.LastVertexOf(req.Producer)}
	resp.LowestRound, resp.Held = n.dag.LowestRound()

	return network.EncodeGetLastVertexResp(resp), nil
}

// askOtherFounders asks every other founder of the network file, all at once, for the
// last vertex it holds from this node. It returns an error as soon as one shows that this
// node may have signed before, or gives no answer to conclude from.
func (n *Node) askOtherFounders(limits questionLimits) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	founders := n.cfg.Network.Founders
	refusals := make(chan error, len(founders))

	var asked sync.WaitGroup
	for _, f := range founders {
		if f.Key == genesis.Hex32(n.myPubkey()) {
			continue
		}

		asked.Go(func() {
			if err := n.askFounder(ctx, f, limits); err != nil {
				refusals <- fmt.Errorf("founder %x at %s %w\nif this node has run before, pass --bootstrap-addr to sync from a node of the network", f.Key, f.Address, err)
				cancel()
			}
		})
	}

	asked.Wait()
	close(refusals)

	// The first one is the reason. The others may only be questions it interrupted.
	return <-refusals
}

// askFounder connects to a founder and judges its answer. One that cannot be reached is
// no obstacle, or the first founder up would never start.
func (n *Node) askFounder(ctx context.Context, f genesis.Founder, limits questionLimits) error {
	peer, err := n.network.Connect(f.Address)
	if err == nil && !bytes.Equal(peer.PublicKey(), f.Key[:]) {
		return fmt.Errorf("is not there: key %x answers at that address", peer.PublicKey())
	}

	// A founder this node cannot dial may have dialed it.
	if err != nil && n.network.GetPeer(f.Key[:]) == nil {
		logger.Warn("founder not reached, starting without its answer", "founder", fmt.Sprintf("%x", f.Key), "addr", f.Address, "error", err)
		return nil
	}

	answer, err := n.askLastVertex(ctx, f, limits)
	if err != nil {
		return fmt.Errorf("was reached and gave no usable answer:\n%w", err)
	}

	return n.checkAnswer(answer)
}

// checkAnswer looks in the answer of a founder for a reason not to start. A vertex this
// node did not sign proves nothing about it, but an honest founder never answers one: it
// is not an absence either, and nothing can be concluded.
func (n *Node) checkAnswer(answer *network.GetLastVertexResponse) error {
	if len(answer.Vertex) > 0 {
		author, round, ok := consensus.VertexAuthor(answer.Vertex)
		if !ok || author != n.myPubkey() {
			return errors.New("was reached and gave no usable answer: it shows a vertex this node did not sign")
		}

		return fmt.Errorf("holds a vertex signed by this node's key at round %d", round)
	}

	if answer.Held && answer.LowestRound > 0 {
		return fmt.Errorf("holds vertices from round %d on, and cannot show whether this node signed any before", answer.LowestRound)
	}

	return nil
}

// askLastVertex asks a founder for the last vertex it holds from this node, again after a
// failure as long as tries are left.
func (n *Node) askLastVertex(ctx context.Context, f genesis.Founder, limits questionLimits) (*network.GetLastVertexResponse, error) {
	for try := 1; ; try++ {
		answer, err := n.requestLastVertex(ctx, f, limits.request)
		if err == nil || try >= limits.tries {
			return answer, err
		}

		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(limits.pause):
		}
	}
}

// requestLastVertex asks a founder once for the last vertex it holds from this node.
func (n *Node) requestLastVertex(ctx context.Context, f genesis.Founder, timeout time.Duration) (*network.GetLastVertexResponse, error) {
	peer := n.network.GetPeer(f.Key[:])
	if peer == nil {
		return nil, errors.New("connection lost")
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	data, err := peer.Request(ctx, network.EncodeGetLastVertex(&network.GetLastVertexRequest{Producer: n.myPubkey()}))
	if err != nil {
		return nil, fmt.Errorf("request the last vertex:\n%w", err)
	}

	answer, err := network.DecodeGetLastVertexResp(data)
	if err != nil {
		return nil, fmt.Errorf("read the last vertex:\n%w", err)
	}

	return answer, nil
}
